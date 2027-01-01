//go:build e2e && recovery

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
	"testing"
	"time"
)

func TestReconnect(t *testing.T) {
	defer topo.reset()
	sender := topo.vnic(2, 1)
	target := topo.vnic(1, 3)
	sender.post(t, "unicast", target.uuid, "string-3")
	if !waitFor(2*time.Second, func() bool { return target.posts() == 1 }) {
		t.Fatal(target.alias, " post count is ", target.posts(), " instead of 1")
	}

	// A message larger than the maximum drops the socket, and the vnic reconnects
	sender.must("POST", "/oversize", nil, nil, nil)
	for i := 0; i < 3; i++ {
		sender.post(t, "unicast", target.uuid, "string-3")
	}
	if !waitFor(15*time.Second, func() bool { return target.posts() == 4 }) {
		t.Fatal("Post count is ", target.posts(), " instead of 4 after reconnect")
	}

	// The reconnected vnic is a participant again, and all agree on a leader
	if !waitFor(20*time.Second, func() bool { return agreedLeader(topo.serviceVnics()) != "" }) {
		t.Fatal("The reconnected vnic is not a participant again")
	}
}

func TestDestinationUnreachable(t *testing.T) {
	defer topo.reset()
	sender := topo.vnic(3, 2)
	target := topo.vnic(1, 1)
	sender.post(t, "unicast", target.uuid, "string-3")
	if !waitFor(2*time.Second, func() bool { return target.posts() == 1 }) {
		t.Fatal(target.alias, " post count is ", target.posts(), " instead of 1")
	}

	uuid := target.uuid
	target.must("POST", "/shutdown", nil, nil, nil)
	defer topo.renew(target)

	if !waitFor(5*time.Second, func() bool { return sender.healthOf(uuid) == nil }) {
		t.Fatal(target.alias, " is not down")
	}
	sender.post(t, "unicast", uuid, "string-3")
	failed := func() int { return sender.counters(serviceName, 0).Failed }
	if !waitFor(5*time.Second, func() bool { return failed() == 1 }) {
		t.Fatal(sender.alias, " fail count is ", failed(), " instead of 1")
	}
}

// leaderArea is the service area whose leader the topology setup waits for
const leaderArea = byte(1)

// agreedLeader returns the leader of the test service if every given node knows
// the same one, it is one of them, and they are all its participants.
func agreedLeader(nodes []*endpoint) string {
	leader, _ := nodes[0].services(serviceName, leaderArea)
	found := false
	for _, e := range nodes {
		known, participants := e.services(serviceName, leaderArea)
		if known != leader || len(participants) != len(nodes) {
			return ""
		}
		found = found || e.uuid == leader
	}
	if !found {
		return ""
	}
	return leader
}

func TestLeader(t *testing.T) {
	defer topo.reset()
	all := topo.serviceVnics()
	before := ""
	// An earlier test may have just renewed a node
	if !waitFor(20*time.Second, func() bool {
		before = agreedLeader(all)
		return before != ""
	}) {
		for _, e := range all {
			known, participants := e.services(serviceName, leaderArea)
			t.Log(e.alias, " has the leader '", known, "' and ", len(participants), " participants")
		}
		t.Fatal("The nodes do not agree on a leader")
	}
	var leader *endpoint
	survivors := []*endpoint{}
	for _, e := range all {
		if e.uuid == before {
			leader = e
		} else {
			survivors = append(survivors, e)
		}
	}

	leader.must("POST", "/shutdown", nil, nil, nil)
	defer func() {
		topo.renew(leader)
		if !waitFor(20*time.Second, func() bool { return agreedLeader(topo.serviceVnics()) != "" }) {
			t.Error("The nodes did not agree on a leader after the old one returned")
		}
	}()

	if !waitFor(20*time.Second, func() bool {
		next := agreedLeader(survivors)
		return next != "" && next != before
	}) {
		for _, e := range survivors {
			known, participants := e.services(serviceName, leaderArea)
			t.Log(e.alias, " has the leader '", known, "' and ", len(participants), " participants")
		}
		t.Fatal("Expected the other nodes to agree on a new leader instead of ", before)
	}
}
