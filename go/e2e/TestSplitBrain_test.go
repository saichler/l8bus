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
	"fmt"
	"testing"
	"time"
)

const (
	// S1 runs on every vnic, S2 only on two vnics that do not win the election
	splitS1    = "SplitS1"
	splitS2    = "SplitS2"
	splitGroup = "SplitGrp"
	splitPort  = 21000
)

// newTestVnet adds a vnet, connected to no other, to the vnet pod of a worker.
func newTestVnet(t *testing.T, vnet int, name string, port int) *endpoint {
	pod := topo.vnets[vnet-1]
	if err := pod.call("POST", "/vnets", nil, map[string]any{"name": name, "port": port}, nil); err != nil {
		t.Fatal(err)
	}
	result := &endpoint{url: pod.url, on: name, ip: pod.ip, alias: name}
	t.Cleanup(func() { result.must("DELETE", "/endpoints", nil, nil, nil) })
	result.uuid = result.info().Uuid
	return result
}

// newVnicOf adds a vnic with a chosen uuid to the observer pod of a worker,
// connected to the vnet of that worker on the given port.
func newVnicOf(t *testing.T, vnet, port int, name, uuid string) *endpoint {
	pod := topo.vnic(vnet, vnicsPerVnet)
	spec := map[string]any{"name": name, "uuid": uuid, "vnetPort": port}
	if err := pod.call("POST", "/vnics", nil, spec, nil); err != nil {
		t.Fatal(err)
	}
	result := &endpoint{url: pod.url, on: name, ip: pod.ip, alias: name, uuid: uuid}
	t.Cleanup(func() { result.must("DELETE", "/endpoints", nil, nil, nil) })
	return result
}

// connectVnets connects every vnet to the ones after it.
func connectVnets(t *testing.T, vnets []*endpoint, port int) {
	for i := 0; i < len(vnets)-1; i++ {
		for j := i + 1; j < len(vnets); j++ {
			in := map[string]any{"host": vnets[j].ip, "port": port}
			if err := vnets[i].call("POST", "/connect", nil, in, nil); err != nil {
				t.Fatal("Failed to connect the vnets: ", err)
			}
		}
	}
}

func activateInGroup(t *testing.T, service string, nic *endpoint) {
	in := map[string]any{"service": service, "stateful": true, "noVoter": true, "group": splitGroup}
	if err := nic.call("POST", "/activate", nil, in, nil); err != nil {
		t.Fatal("Failed to activate ", service, ": ", err)
	}
}

// leadersOf describes the group leader and the participants that each vnic sees.
func leadersOf(nics []*endpoint, service string) string {
	result := ""
	for _, nic := range nics {
		leader, participants := nic.services(service, 0)
		result += fmt.Sprint("\n ", nic.alias, " leader=", leader, " participants=", len(participants))
	}
	return result
}

// checkLeaderRequests sends a Leader message from every vnic and checks that one
// instance handles all of them: the expected one, if there is one.
func checkLeaderRequests(t *testing.T, service string, nics, instances []*endpoint, expected *endpoint) {
	topo.reset()
	for _, nic := range nics {
		result := nic.send(sendSpec{Mode: "leader", Service: service, Text: service})
		if result.Error != "" {
			t.Error("Leader message for ", service, " failed: ", result.Error)
		}
	}
	total := func() int {
		sum := 0
		for _, nic := range instances {
			sum += nic.counters(service, 0).Post
		}
		return sum
	}
	if !waitFor(10*time.Second, func() bool { return total() >= len(nics) }) {
		t.Error("Not all the Leader messages for ", service, " arrived")
	}
	for _, nic := range instances {
		n := nic.counters(service, 0).Post
		if n != 0 && n != len(nics) {
			t.Error(service, ": ", nic.alias, " handled ", n, " of ", len(nics), " Leader messages")
		}
		if nic == expected && n != len(nics) {
			t.Error(service, ": expected the leader ", nic.alias, " to handle all the Leader messages, handled ", n)
		}
	}
}

// TestSplitBrain activates services while the vnets are not connected, so the
// instances behind each vnet elect their own leader, and checks that connecting
// the vnets leaves one leader for the group.
func TestSplitBrain(t *testing.T) {
	vnets := []*endpoint{}
	for v := 1; v <= vnetCount; v++ {
		vnets = append(vnets, newTestVnet(t, v, "split-vnet", splitPort))
	}

	// Two vnics behind each vnet. Their uuids rise, so the last one wins.
	nics := []*endpoint{}
	for v := 1; v <= vnetCount; v++ {
		for j := 1; j <= 2; j++ {
			uuid := fmt.Sprintf("00000000-0000-0000-0000-0000000003%d%d", v, j)
			nics = append(nics, newVnicOf(t, v, splitPort, fmt.Sprint("split-", v, j), uuid))
		}
	}
	s2 := []*endpoint{}
	for i, nic := range nics {
		activateInGroup(t, splitS1, nic)
		if i == 1 || i == 3 {
			activateInGroup(t, splitS2, nic)
			s2 = append(s2, nic)
		}
	}

	// Each vnet has its own leader
	split := func() bool {
		for i, nic := range nics {
			if leader, _ := nic.services(splitS1, 0); leader != nics[i/2*2+1].uuid {
				return false
			}
		}
		return true
	}
	if !waitFor(20*time.Second, split) {
		t.Fatal("Each vnet should have its own leader before they are connected", leadersOf(nics, splitS1))
	}
	// Let the second round of the activation (2 seconds later) end
	time.Sleep(4 * time.Second)

	connectVnets(t, vnets, splitPort)

	winner := nics[len(nics)-1]
	merged := func() bool {
		for _, nic := range nics {
			leader, participants := nic.services(splitS1, 0)
			if leader != winner.uuid || len(participants) != len(nics) {
				return false
			}
		}
		return true
	}
	if !waitFor(30*time.Second, merged) {
		t.Fatal("The instances did not agree on one leader after the vnets connected", leadersOf(nics, splitS1))
	}
	// Let the leader messages of the elections reach all the vnets
	time.Sleep(2 * time.Second)

	checkLeaderRequests(t, splitS1, nics, nics, winner)
	checkLeaderRequests(t, splitS2, nics, s2, nil)
	if !merged() {
		t.Error("The leader did not stay: ", leadersOf(nics, splitS1))
	}
}
