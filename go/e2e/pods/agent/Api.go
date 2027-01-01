package agent

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/saichler/l8bus/go/overlay/health"
	"github.com/saichler/l8bus/go/overlay/protocol"
	"github.com/saichler/l8test/go/infra/t_service"
	"github.com/saichler/l8types/go/ifs"
	"github.com/saichler/l8types/go/testtypes"
	"github.com/saichler/l8types/go/types/l8health"
)

type healthInfo struct {
	Uuid       string             `json:"uuid"`
	Alias      string             `json:"alias"`
	IsVnet     bool               `json:"isVnet"`
	Replica    string             `json:"replica"`
	Services   map[string][]int32 `json:"services"`
	HasStats   bool               `json:"hasStats"`
	TxMsgCount int64              `json:"txMsgCount"`
}

func handlerKey(service string, area byte) string {
	return service + "/" + strconv.Itoa(int(area))
}

func toInfo(hp *l8health.L8Health) *healthInfo {
	info := &healthInfo{Uuid: hp.AUuid, Alias: hp.Alias, IsVnet: hp.IsVnet, Replica: hp.Replica,
		Services: make(map[string][]int32)}
	if hp.Services != nil {
		for name, areas := range hp.Services.ServiceToAreas {
			list := []int32{}
			for area := range areas.Areas {
				list = append(list, area)
			}
			info.Services[name] = list
		}
	}
	if hp.Stats != nil {
		info.HasStats = true
		info.TxMsgCount = int64(hp.Stats.TxMsgCount)
	}
	return info
}

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, code int, err error) {
	http.Error(w, err.Error(), code)
}

func areaOf(r *http.Request) byte {
	area, _ := strconv.Atoi(r.URL.Query().Get("area"))
	return byte(area)
}

// Handler is the control API. Requests act on the endpoint named by the "on"
// query parameter, or on defaultName.
func (this *Agent) Handler(defaultName string) http.Handler {
	mux := http.NewServeMux()
	on := func(pattern string, f func(*endpoint, http.ResponseWriter, *http.Request)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			name := r.URL.Query().Get("on")
			if name == "" {
				name = defaultName
			}
			ep := this.get(name)
			if ep == nil {
				fail(w, http.StatusNotFound, fmt.Errorf("no endpoint %q", name))
				return
			}
			f(ep, w, r)
		})
	}

	on("GET /info", info)
	on("GET /health", healthList)
	on("GET /services", services)
	on("GET /counters", counters)
	on("POST /activate", activate)
	on("POST /send", send)
	on("POST /connect", connect)
	on("POST /claim", claim)
	on("POST /multipart/reassembly", reassembly)
	on("POST /multipart/timeout", partTimeout)
	on("POST /oversize", func(ep *endpoint, w http.ResponseWriter, r *http.Request) {
		// Larger than the maximum: sending it drops the socket, and the vnic reconnects
		ep.nic.SendMessage(make([]byte, ep.nic.Resources().SysConfig().MaxDataSize+1))
		reply(w, true)
	})
	on("POST /shutdown", func(ep *endpoint, w http.ResponseWriter, r *http.Request) {
		ep.nic.Shutdown()
		reply(w, true)
	})
	mux.HandleFunc("POST /renew", func(w http.ResponseWriter, r *http.Request) {
		if err := this.renew(defaultName); err != nil {
			fail(w, http.StatusInternalServerError, err)
			return
		}
		reply(w, true)
	})
	mux.HandleFunc("POST /reset", func(w http.ResponseWriter, r *http.Request) {
		this.mtx.RLock()
		defer this.mtx.RUnlock()
		for _, ep := range this.endpoints {
			for _, handler := range ep.handlers {
				handler.Reset()
			}
		}
		reply(w, true)
	})
	mux.HandleFunc("POST /set", this.set)
	mux.HandleFunc("GET /messages", messages)
	mux.HandleFunc("POST /vnics", func(w http.ResponseWriter, r *http.Request) {
		spec := VnicSpec{}
		if err := json.NewDecoder(r.Body).Decode(&spec); err != nil {
			fail(w, http.StatusBadRequest, err)
			return
		}
		if err := this.StartVnic(spec); err != nil {
			fail(w, http.StatusInternalServerError, err)
			return
		}
		reply(w, true)
	})
	mux.HandleFunc("POST /vnets", func(w http.ResponseWriter, r *http.Request) {
		spec := struct {
			Name      string `json:"name"`
			Port      uint32 `json:"port"`
			Secondary bool   `json:"secondary"`
		}{}
		if err := json.NewDecoder(r.Body).Decode(&spec); err != nil {
			fail(w, http.StatusBadRequest, err)
			return
		}
		if err := this.StartVnet(spec.Name, spec.Port, spec.Secondary, ""); err != nil {
			fail(w, http.StatusInternalServerError, err)
			return
		}
		reply(w, true)
	})
	mux.HandleFunc("DELETE /endpoints", func(w http.ResponseWriter, r *http.Request) {
		name := r.URL.Query().Get("on")
		if name == "" || name == defaultName {
			fail(w, http.StatusBadRequest, fmt.Errorf("cannot delete %q", name))
			return
		}
		this.remove(name)
		reply(w, true)
	})
	return mux
}

func info(ep *endpoint, w http.ResponseWriter, r *http.Request) {
	config := ep.nic.Resources().SysConfig()
	result := map[string]any{"alias": config.LocalAlias, "uuid": config.LocalUuid}
	if ep.vnet != nil {
		result["external"] = ep.vnet.ExternalCount()
		result["local"] = ep.vnet.LocalCount()
	}
	reply(w, result)
}

// healthList returns all the health records the endpoint has, or the one of the
// "uuid" parameter; null when there is none.
func healthList(ep *endpoint, w http.ResponseWriter, r *http.Request) {
	res := ep.nic.Resources()
	if uuid := r.URL.Query().Get("uuid"); uuid != "" {
		hp := health.HealthOf(uuid, res)
		if hp == nil {
			reply(w, nil)
			return
		}
		reply(w, toInfo(hp))
		return
	}
	result := []*healthInfo{}
	for _, hp := range health.All(res) {
		result = append(result, toInfo(hp))
	}
	reply(w, result)
}

func services(ep *endpoint, w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("name")
	s := ep.nic.Resources().Services()
	participants := []string{}
	for uuid := range s.GetParticipants(name, areaOf(r)) {
		participants = append(participants, uuid)
	}
	reply(w, map[string]any{"leader": s.GetLeader(name, areaOf(r)), "participants": participants})
}

func counters(ep *endpoint, w http.ResponseWriter, r *http.Request) {
	key := handlerKey(r.URL.Query().Get("service"), areaOf(r))
	h, ok := ep.handlers[key]
	if !ok {
		fail(w, http.StatusNotFound, fmt.Errorf("no handler %s", key))
		return
	}
	reply(w, map[string]int{"post": h.PostN(), "put": h.PutN(), "patch": h.PatchN(),
		"get": h.GetN(), "delete": h.DeleteN(), "failed": h.FailedN()})
}

// activate adds a plain test service, voting in elections when stateful. A
// service of a group does not vote when noVoter is set.
func activate(ep *endpoint, w http.ResponseWriter, r *http.Request) {
	spec := struct {
		Service  string `json:"service"`
		Stateful bool   `json:"stateful"`
		Group    string `json:"group"`
		NoVoter  bool   `json:"noVoter"`
	}{}
	if err := json.NewDecoder(r.Body).Decode(&spec); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	sla := ifs.NewServiceLevelAgreement(&t_service.TestServiceHandler{}, spec.Service, 0, spec.Stateful, nil)
	sla.SetVoter(spec.Stateful && !spec.NoVoter)
	if spec.Group != "" {
		sla.SetServiceGroup(spec.Group)
	}
	ep.nic.Resources().Registry().Register(&testtypes.TestProto{})
	if err := ep.activate(sla, ep.nic.Resources().SysConfig().LocalAlias); err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	reply(w, true)
}

// set changes settings that are global to the process or to its vnics.
func (this *Agent) set(w http.ResponseWriter, r *http.Request) {
	spec := struct {
		MultiPart *bool  `json:"multiPart"`
		KeepAlive *int64 `json:"keepAlive"`
	}{}
	if err := json.NewDecoder(r.Body).Decode(&spec); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	if spec.MultiPart != nil {
		protocol.MultiPartEnabled = *spec.MultiPart
	}
	if spec.KeepAlive != nil {
		this.mtx.RLock()
		defer this.mtx.RUnlock()
		for _, ep := range this.endpoints {
			if ep.vnet == nil {
				ep.nic.Resources().SysConfig().KeepAliveIntervalSeconds = *spec.KeepAlive
			}
		}
	}
	reply(w, true)
}

// messages counts the messages this process logged for a service and action,
// or all of them without a service.
func messages(w http.ResponseWriter, r *http.Request) {
	service := r.URL.Query().Get("service")
	if service == "" {
		reply(w, protocol.MsgLog.Total())
		return
	}
	action, _ := strconv.Atoi(r.URL.Query().Get("action"))
	prefix := fmt.Sprintf("\"%s%d%d\",", service, areaOf(r), action)
	count := 0
	for _, line := range strings.Split(string(protocol.MsgLog.CSV()), "\n") {
		if strings.HasPrefix(line, prefix) {
			count, _ = strconv.Atoi(strings.Trim(line[len(prefix):], "\""))
		}
	}
	reply(w, count)
}
