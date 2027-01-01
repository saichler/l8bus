package agent

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/saichler/l8bus/go/overlay/protocol"
	"github.com/saichler/l8types/go/ifs"
	"github.com/saichler/l8types/go/testtypes"
)

type sendSpec struct {
	// Mode is multicast, unicast, leader, request or roundrobin
	Mode        string `json:"mode"`
	Destination string `json:"destination"`
	Service     string `json:"service"`
	Area        byte   `json:"area"`
	Text        string `json:"text"`
	// Large replaces Text with a payload that needs more than three parts
	Large bool `json:"large"`
	// Count repeats a unicast; each message gets its own key
	Count   int `json:"count"`
	Timeout int `json:"timeout"`
}

type sendResult struct {
	Error string `json:"error,omitempty"`
	// Matched tells whether a request's reply carried the text that was sent
	Matched bool `json:"matched,omitempty"`
}

func largeString() string {
	b := make([]byte, protocol.MaxPartSize*3+12345)
	for i := range b {
		b[i] = byte('a' + i%26)
	}
	return string(b)
}

// send POSTs a TestProto from the endpoint.
func send(ep *endpoint, w http.ResponseWriter, r *http.Request) {
	spec := sendSpec{}
	if err := json.NewDecoder(r.Body).Decode(&spec); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	text := spec.Text
	if spec.Large {
		text = largeString()
	}
	pb := &testtypes.TestProto{MyString: text}
	result := sendResult{}
	var err error
	var resp ifs.IElements

	switch spec.Mode {
	case "multicast":
		err = ep.nic.Multicast(spec.Service, spec.Area, ifs.POST, pb)
	case "leader":
		err = ep.nic.Leader(spec.Service, spec.Area, ifs.POST, pb)
	case "unicast":
		for i := 0; i < max(spec.Count, 1) && err == nil; i++ {
			if spec.Count > 0 {
				pb = &testtypes.TestProto{MyString: fmt.Sprint("Str-", i), MyInt32: int32(i)}
			}
			err = ep.nic.Unicast(spec.Destination, spec.Service, spec.Area, ifs.POST, pb)
		}
	case "request":
		resp = ep.nic.Request(spec.Destination, spec.Service, spec.Area, ifs.POST, pb, spec.Timeout)
	case "roundrobin":
		resp = ep.nic.RoundRobinRequest(spec.Service, spec.Area, ifs.POST, pb, spec.Timeout)
	default:
		fail(w, http.StatusBadRequest, fmt.Errorf("unknown mode %q", spec.Mode))
		return
	}

	if resp != nil {
		err = resp.Error()
		if err == nil {
			echo, ok := resp.Element().(*testtypes.TestProto)
			result.Matched = ok && echo.MyString == text
		}
	}
	if err != nil {
		result.Error = err.Error()
	}
	reply(w, result)
}
