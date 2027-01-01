//go:build e2e && scale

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

func scaleTest(t *testing.T, size, expected int, timeout time.Duration) bool {
	start := time.Now()
	target := topo.vnic(2, 1)
	result := topo.vnic(1, 2).send(sendSpec{Mode: "unicast", Destination: target.uuid, Service: serviceName,
		Count: size})
	if result.Error != "" {
		t.Error(result.Error)
		return false
	}
	waitFor(timeout, func() bool { return target.posts() >= expected })
	t.Log("Scale test for ", size, " took ", time.Since(start))
	if n := target.posts(); n != expected {
		t.Error("Post count is ", n, " instead of ", expected)
		return false
	}
	return true
}

func TestScale(t *testing.T) {
	defer topo.reset()
	expected := 0
	for _, step := range []struct {
		size    int
		timeout time.Duration
	}{{1000, 4 * time.Second}, {10000, 4 * time.Second}, {100000, 10 * time.Second}, {1000000, 20 * time.Second}} {
		expected += step.size
		if !scaleTest(t, step.size, expected, step.timeout) {
			return
		}
	}
}
