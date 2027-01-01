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
	"testing"
	"time"
)

func TestTopologyHealth(t *testing.T) {
	defer topo.reset()
	for _, e := range topo.allVnics() {
		if hp := e.health(); len(hp) < healthPoints {
			t.Fatal("Expected ", e.alias, " to have ", healthPoints, " health points, but it has ", len(hp))
		}
	}
	first := topo.vnic(1, 1).health()
	for v := 2; v <= vnetCount; v++ {
		for uuid, h := range topo.vnic(v, 1).health() {
			if _, ok := first[uuid]; !ok {
				t.Error("Health point ", uuid, " ", h.Alias, " of vnet ", v, " is unknown to vnet 1")
			}
		}
	}
}

// onePostEach tells whether every service node got exactly one POST.
func onePostEach() bool {
	for _, e := range topo.serviceVnics() {
		if e.posts() != 1 {
			return false
		}
	}
	return true
}

func TestSendMultiCast(t *testing.T) {
	defer topo.reset()
	topo.vnic(2, 1).post(t, "multicast", "", "string-3")
	if !waitFor(2*time.Second, onePostEach) {
		for _, e := range topo.serviceVnics() {
			t.Error("Expected 1 post on ", e.alias, " but got ", e.posts())
		}
	}
}

func TestUniCast(t *testing.T) {
	defer topo.reset()
	target := topo.vnic(3, 3)
	topo.vnic(1, 2).post(t, "unicast", target.uuid, "string-3")
	if !waitFor(time.Second, func() bool { return target.posts() == 1 }) {
		t.Fatal(target.alias, " post count is ", target.posts(), " instead of 1")
	}
}

func TestUniCastService(t *testing.T) {
	defer topo.reset()
	topo.vnic(1, 2).post(t, "unicast", "", "string-3")
	if !waitFor(time.Second, func() bool { return topo.posts() == 1 }) {
		t.Fatal("Count is ", topo.posts(), " instead of 1")
	}
}
