//go:build e2e

// © 2025 Sharon Aicler (saichler@gmail.com)
//
// Layer 8 Ecosystem is licensed under the Apache License, Version 2.0.
// You may obtain a copy of the License at:
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package e2e

// The client of the control API that kindctl's vnet and node services serve.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"testing"
	"time"
)

// Actions of ifs, as message counts name them
const (
	actionHandle             = 8
	actionElectionRequest    = 10
	actionElectionResponse   = 11
	actionLeaderAnnouncement = 12
	actionServiceRegister    = 17
	actionServiceQuery       = 19
)

const (
	serviceName = "Tests"
)

var httpClient = &http.Client{Timeout: 10 * time.Minute}

// endpoint is a vnet or a vnic inside a pod.
type endpoint struct {
	url string // control API of the pod
	on  string // name of an extra endpoint; empty for the pod's own
	ip  string // IP of the pod's worker node

	alias string
	uuid  string
}

type info struct {
	Alias    string `json:"alias"`
	Uuid     string `json:"uuid"`
	External int    `json:"external"`
	Local    int    `json:"local"`
}

type healthRecord struct {
	Uuid       string             `json:"uuid"`
	Alias      string             `json:"alias"`
	Services   map[string][]int32 `json:"services"`
	HasStats   bool               `json:"hasStats"`
	TxMsgCount int64              `json:"txMsgCount"`
}

type counters struct {
	Post   int `json:"post"`
	Failed int `json:"failed"`
}

type sendSpec struct {
	Mode        string `json:"mode"`
	Destination string `json:"destination,omitempty"`
	Service     string `json:"service"`
	Area        byte   `json:"area"`
	Text        string `json:"text,omitempty"`
	Large       bool   `json:"large,omitempty"`
	Count       int    `json:"count,omitempty"`
	Timeout     int    `json:"timeout,omitempty"`
}

type sendResult struct {
	Error   string `json:"error"`
	Matched bool   `json:"matched"`
}

func (this *endpoint) call(method, path string, query url.Values, in, out any) error {
	if query == nil {
		query = url.Values{}
	}
	if this.on != "" {
		query.Set("on", this.on)
	}
	var body io.Reader
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, this.url+path+"?"+query.Encode(), body)
	if err != nil {
		return err
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s %s of %s: %s: %s", method, path, this.alias, resp.Status, bytes.TrimSpace(data))
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(data, out)
}

// must panics on an API failure: the cluster is broken, and no result is valid.
func (this *endpoint) must(method, path string, query url.Values, in, out any) {
	if err := this.call(method, path, query, in, out); err != nil {
		panic(err)
	}
}

func (this *endpoint) info() info {
	result := info{}
	this.must("GET", "/info", nil, nil, &result)
	return result
}

func (this *endpoint) health() map[string]healthRecord {
	list := []healthRecord{}
	this.must("GET", "/health", nil, nil, &list)
	result := make(map[string]healthRecord)
	for _, h := range list {
		result[h.Uuid] = h
	}
	return result
}

// healthOf returns nil when the endpoint has no record of uuid.
func (this *endpoint) healthOf(uuid string) *healthRecord {
	var result *healthRecord
	this.must("GET", "/health", url.Values{"uuid": {uuid}}, nil, &result)
	return result
}

func serviceQuery(service string, area byte) url.Values {
	return url.Values{"name": {service}, "service": {service}, "area": {fmt.Sprint(area)}}
}

func (this *endpoint) services(service string, area byte) (string, []string) {
	result := struct {
		Leader       string   `json:"leader"`
		Participants []string `json:"participants"`
	}{}
	this.must("GET", "/services", serviceQuery(service, area), nil, &result)
	return result.Leader, result.Participants
}

func (this *endpoint) counters(service string, area byte) counters {
	result := counters{}
	this.must("GET", "/counters", serviceQuery(service, area), nil, &result)
	return result
}

// posts is the number of POSTs the Tests service of area 0 handled.
func (this *endpoint) posts() int {
	return this.counters(serviceName, 0).Post
}

func (this *endpoint) activate(t *testing.T, service string, stateful bool) {
	in := map[string]any{"service": service, "stateful": stateful}
	if err := this.call("POST", "/activate", nil, in, nil); err != nil {
		t.Error("Failed to activate ", service, ": ", err)
	}
}

func (this *endpoint) send(spec sendSpec) sendResult {
	result := sendResult{}
	this.must("POST", "/send", nil, spec, &result)
	return result
}

// post sends a POST to the Tests service and fails the test on an error.
func (this *endpoint) post(t *testing.T, mode, destination, text string) {
	t.Helper()
	result := this.send(sendSpec{Mode: mode, Destination: destination, Service: serviceName, Text: text})
	if result.Error != "" {
		t.Fatal(mode, " from ", this.alias, ": ", result.Error)
	}
}

// messages counts what the pod logged for a service and action.
func (this *endpoint) messages(service string, action int) int {
	result := 0
	query := url.Values{"service": {service}, "area": {"0"}, "action": {fmt.Sprint(action)}}
	this.must("GET", "/messages", query, nil, &result)
	return result
}

func (this *endpoint) totalMessages() int {
	result := 0
	this.must("GET", "/messages", nil, nil, &result)
	return result
}

// waitFor polls until cond is true, as l8test's WaitForCondition does.
func waitFor(timeout time.Duration, cond func() bool) bool {
	end := time.Now().Add(timeout)
	for {
		if cond() {
			return true
		}
		if time.Now().After(end) {
			return false
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// holds polls a condition that has to stay true, such as "nothing more arrived",
// and returns false as soon as it is not. Only watching for a while can show that
// something does not happen.
func holds(period time.Duration, cond func() bool) bool {
	return !waitFor(period, func() bool { return !cond() })
}
