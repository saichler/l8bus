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

// An external vnic connects to a vnet on another machine, given as RemoteVnet.
func TestExternalVnic(t *testing.T) {
	const port = 27555
	host := topo.vnets[0]
	start := func(pod *endpoint, path, name string, spec map[string]any) {
		spec["name"] = name
		if err := pod.call("POST", path, nil, spec, nil); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			extra := &endpoint{url: pod.url, on: name}
			extra.must("DELETE", "/endpoints", nil, nil, nil)
		})
	}
	// A vnet of its own, which also has the health service of external vnics
	start(host, "/vnets", "ext-vnet", map[string]any{"port": port, "secondary": true})
	start(topo.vnic(1, 4), "/vnics", "ext-1", map[string]any{"vnetPort": port})
	start(topo.vnic(2, 4), "/vnics", "ext-2", map[string]any{"vnetPort": port, "remoteVnet": host.ip})
}
