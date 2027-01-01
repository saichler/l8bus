package agent

// Operations of single tests: connecting vnets, claiming a leadership, and the
// checks of multi-part messages, which run inside the pod.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/saichler/l8bus/go/overlay/protocol"
	"github.com/saichler/l8types/go/ifs"
	"github.com/saichler/l8types/go/types/l8system"
)

// connect connects the vnet of the endpoint to another one.
func connect(ep *endpoint, w http.ResponseWriter, r *http.Request) {
	spec := struct {
		Host string `json:"host"`
		Port uint32 `json:"port"`
	}{}
	if err := json.NewDecoder(r.Body).Decode(&spec); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	if ep.vnet == nil {
		fail(w, http.StatusBadRequest, errors.New("not a vnet"))
		return
	}
	if err := ep.vnet.ConnectNetworks(spec.Host, spec.Port); err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	reply(w, true)
}

// claim tells the vnet that the instance of the service on the vnic is the
// leader, as an instance does when it wins an election.
func claim(ep *endpoint, w http.ResponseWriter, r *http.Request) {
	config := ep.nic.Resources().SysConfig()
	data := &l8system.L8SystemMessage_ServiceData{ServiceData: &l8system.L8ServiceData{
		Services:    []*l8system.L8ServiceKey{{ServiceName: r.URL.Query().Get("service")}},
		ServiceUuid: config.LocalUuid,
		VnetUuid:    config.RemoteUuid,
		Leader:      true,
	}}
	sysmsg := &l8system.L8SystemMessage{Action: l8system.L8SystemAction_Service_Add, Data: data, Publish: true}
	if err := ep.nic.Multicast(ifs.SysMsg, ifs.SysAreaPrimary, ifs.POST, sysmsg); err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	reply(w, true)
}

// splitParts splits a large message into its parts.
func splitParts(p *protocol.Protocol, data []byte) ([][]byte, error) {
	msg := &ifs.Message{}
	msg.Init("destination-xxxxxxxxxxxxxxxxxxxxxxxxx", "svc", 0, ifs.P8, ifs.M_All, ifs.POST,
		"source-xxxxxxxxxxxxxxxxxxxxxxxxxxxxx", "vnet-xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx", data,
		true, false, 7, ifs.NotATransaction, "", "", 0, 0, 0, 0, 0, 0, false)
	if !protocol.NeedsSplit(msg) {
		return nil, errors.New("expected the message to need a split")
	}
	return p.CreateParts(msg)
}

// checkReassembly adds the parts out of order, with a duplicate.
func checkReassembly(p *protocol.Protocol) error {
	data := []byte(largeString())
	parts, err := splitParts(p, data)
	if err != nil {
		return err
	}
	if len(parts) != 4 {
		return fmt.Errorf("expected 4 parts, got %d", len(parts))
	}
	for _, i := range []int{2, 0, 2, 3} {
		msg, err := p.MessageOf(parts[i])
		if err != nil {
			return err
		}
		if !msg.IsMultiPart() {
			return errors.New("a part does not read as multi-part")
		}
		if p.AddPart(msg) != nil {
			return errors.New("completed before all the parts arrived")
		}
	}
	msg, err := p.MessageOf(parts[1])
	if err != nil {
		return err
	}
	whole := p.AddPart(msg)
	if whole == nil {
		return errors.New("not completed after all the parts arrived")
	}
	if whole.IsMultiPart() || !bytes.Equal(whole.Data(), data) || whole.Sequence() != 7 || !whole.Request() {
		return errors.New("the reassembled message differs from the original")
	}
	if p.PartialCount() != 0 {
		return errors.New("the partial was not removed")
	}
	return nil
}

// checkPartTimeout drops a message whose parts stopped arriving.
func checkPartTimeout(p *protocol.Protocol) error {
	saved := protocol.PartTimeout
	protocol.PartTimeout = 300 * time.Millisecond
	defer func() { protocol.PartTimeout = saved }()

	parts, err := splitParts(p, []byte(largeString()))
	if err != nil {
		return err
	}
	msg, err := p.MessageOf(parts[0])
	if err != nil {
		return err
	}
	p.AddPart(msg)
	if p.PartialCount() != 1 {
		return errors.New("expected one partial message")
	}
	time.Sleep(time.Second)
	if p.PartialCount() != 0 {
		return errors.New("the partial message was not dropped after the timeout")
	}
	return nil
}

func runCheck(ep *endpoint, w http.ResponseWriter, check func(*protocol.Protocol) error) {
	protocol.MultiPartEnabled = true
	defer func() { protocol.MultiPartEnabled = false }()
	if err := check(protocol.New(ep.nic)); err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	reply(w, true)
}

func reassembly(ep *endpoint, w http.ResponseWriter, r *http.Request) {
	runCheck(ep, w, checkReassembly)
}

func partTimeout(ep *endpoint, w http.ResponseWriter, r *http.Request) {
	runCheck(ep, w, checkPartTimeout)
}
