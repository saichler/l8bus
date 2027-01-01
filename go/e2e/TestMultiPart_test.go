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

import "testing"

func largeRequest(t *testing.T, mode, destination string) {
	t.Helper()
	result := topo.vnic(3, 1).send(sendSpec{Mode: mode, Destination: destination, Service: serviceName,
		Large: true, Timeout: 10})
	if result.Error != "" {
		t.Fatal(result.Error)
	}
	if !result.Matched {
		t.Fatal("the reply differs from the request")
	}
}

func TestMultiPartRequest(t *testing.T) {
	topo.set("multiPart", true)
	defer topo.set("multiPart", false)
	defer topo.reset()
	largeRequest(t, "request", topo.vnic(1, 2).uuid)
}

func TestMultiPartRoundRobin(t *testing.T) {
	topo.set("multiPart", true)
	defer topo.set("multiPart", false)
	defer topo.reset()
	for i := 0; i < 3; i++ {
		largeRequest(t, "roundrobin", "")
	}
}

// Multi-part is off by default: the request travels whole.
func TestLargeRequestWhole(t *testing.T) {
	defer topo.reset()
	largeRequest(t, "request", topo.vnic(1, 2).uuid)
}

// The parts are added out of order, with a duplicate, inside a pod.
func TestMultiPartReassembly(t *testing.T) {
	if err := topo.vnic(1, 1).call("POST", "/multipart/reassembly", nil, nil, nil); err != nil {
		t.Fatal(err)
	}
}

// A message whose parts stopped arriving is dropped.
func TestMultiPartTimeout(t *testing.T) {
	if err := topo.vnic(1, 1).call("POST", "/multipart/timeout", nil, nil, nil); err != nil {
		t.Fatal(err)
	}
}
