//go:build e2e && functional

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

import (
	"sync"
	"testing"
	"time"
)

const (
	// Runs on all the vnets and on all the vnics, and has no election, so it has no other traffic
	multicastService = "McastAll"
	// Services that a vnet is allowed to share with vnics (see NewVNet), not active in these tests
	vnetLeaderService = "L8Portal"
	vnicLeaderService = "LlmProf"
	// Lower and higher than any generated uuid, to decide who wins the election
	lowUuid1 = "00000000-0000-0000-0000-000000000001"
	lowUuid2 = "00000000-0000-0000-0000-000000000002"
	highUuid = "ffffffff-ffff-ffff-ffff-ffffffffffff"
)

func TestVnetMulticast(t *testing.T) {
	all := topo.all()
	for _, e := range all {
		e.activate(t, multicastService, false)
	}
	// The vnets have told each other about the service when a multicast from each
	// of them reaches every instance
	for _, vnet := range topo.vnets {
		reaches := func() bool {
			topo.reset()
			vnet.send(sendSpec{Mode: "multicast", Service: multicastService, Text: "probe"})
			return waitFor(500*time.Millisecond, func() bool {
				for _, e := range all {
					if e.counters(multicastService, 0).Post == 0 {
						return false
					}
				}
				return true
			})
		}
		if !waitFor(5*time.Second, reaches) {
			t.Fatal("A multicast from ", vnet.alias, " does not reach every instance")
		}
	}

	for i, vnet := range topo.vnets {
		topo.reset()
		handled := topo.messages(multicastService, actionHandle)

		result := vnet.send(sendSpec{Mode: "multicast", Service: multicastService, Text: "multicast"})
		if result.Error != "" {
			t.Fatal("Multicast from ", vnet.alias, " failed: ", result.Error)
		}
		// The vnet sends directly to its own vnics. It handles the message for itself once, and each
		// other vnet handles one message for each of its instances: the vnet and its vnics.
		expected := 1 + (vnetCount - 1) + (vnetCount-1)*vnicsPerVnet
		done := func() bool {
			for _, e := range all {
				if e.counters(multicastService, 0).Post != 1 {
					return false
				}
			}
			return topo.messages(multicastService, actionHandle)-handled == expected
		}
		// A message that is sent again arrives within this time
		if !waitFor(2*time.Second, done) || !holds(500*time.Millisecond, done) {
			for _, e := range all {
				if n := e.counters(multicastService, 0).Post; n != 1 {
					t.Error("Multicast from vnet ", i+1, ": expected ", e.alias, " to get 1 message, got ", n)
				}
			}
			t.Error("Multicast from vnet ", i+1, ": expected the vnets to handle ", expected,
				" messages, handled ", topo.messages(multicastService, actionHandle)-handled)
		}
	}
}

// newTestVnic adds a vnic with a chosen uuid to the observer pod of a vnet.
func newTestVnic(t *testing.T, vnet int, name, uuid string) *endpoint {
	pod := topo.vnic(vnet, vnicsPerVnet)
	if err := pod.call("POST", "/vnics", nil, map[string]any{"name": name, "uuid": uuid}, nil); err != nil {
		t.Fatal(err)
	}
	result := &endpoint{url: pod.url, on: name, ip: pod.ip, alias: name, uuid: uuid}
	t.Cleanup(func() { result.must("DELETE", "/endpoints", nil, nil, nil) })
	return result
}

func checkElection(t *testing.T, service, leader string, nics []*endpoint) {
	for _, nic := range nics {
		nic.activate(t, service, true)
	}
	agreed := func() bool {
		for _, nic := range nics {
			l, participants := nic.services(service, 0)
			if l != leader || len(participants) != len(nics) {
				return false
			}
		}
		return true
	}
	if !waitFor(15*time.Second, agreed) {
		for _, nic := range nics {
			l, participants := nic.services(service, 0)
			t.Log(nic.alias, " has the leader '", l, "' and ", len(participants), " participants")
		}
		t.Error(service, ": expected the leader ", leader, " and ", len(nics), " participants on every node")
		return
	}

	actions := []int{actionElectionRequest, actionElectionResponse, actionLeaderAnnouncement,
		actionServiceRegister, actionServiceQuery}
	count := func() int {
		result := 0
		for _, action := range actions {
			result += topo.messages(service, action)
		}
		return result
	}
	// The election has ended when its messages stop for a second
	before := 0
	ended := func() bool {
		before = count()
		return holds(time.Second, func() bool { return count() == before })
	}
	if !waitFor(10*time.Second, ended) {
		t.Error(service, ": the election messages do not stop")
		return
	}
	// A node that gets no heartbeats starts another election at its first check,
	// one heartbeat timeout (5 seconds) after the announcement
	quiet := func() bool { return count() == before && agreed() }
	if !holds(6*time.Second, quiet) {
		t.Error(service, ": ", count()-before, " more election messages, or the leader ", leader, " did not stay")
	}
}

func TestVnetElection(t *testing.T) {
	vnet := topo.vnets[0]
	low1 := newTestVnic(t, 2, "low-1", lowUuid1)
	low2 := newTestVnic(t, 3, "low-2", lowUuid2)
	high := newTestVnic(t, 3, "high", highUuid)

	wg := &sync.WaitGroup{}
	wg.Add(2)
	go func() {
		defer wg.Done()
		// The vnet has the highest uuid
		checkElection(t, vnetLeaderService, vnet.uuid, []*endpoint{low1, low2, vnet})
	}()
	go func() {
		defer wg.Done()
		// A vnic of another vnet has the highest uuid
		checkElection(t, vnicLeaderService, highUuid, []*endpoint{vnet, low1, high})
	}()
	wg.Wait()
}
