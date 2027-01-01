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

func TestRequest(t *testing.T) {
	defer topo.reset()
	target := topo.vnic(1, 2)
	result := topo.vnic(3, 1).send(sendSpec{Mode: "request", Destination: target.uuid, Service: serviceName,
		Text: "request", Timeout: 5})
	if result.Error != "" {
		t.Fatal(result.Error)
	}
	if !result.Matched {
		t.Fatal("Expected response to be 'request'")
	}
	if n := target.posts(); n != 1 {
		t.Fatal(target.alias, " post count is ", n, " instead of 1")
	}
}
