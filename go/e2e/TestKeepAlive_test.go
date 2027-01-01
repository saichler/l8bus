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

func TestKeepAlive(t *testing.T) {
	const interval = 2
	topo.set("keepAlive", interval)
	defer topo.set("keepAlive", 30)
	defer topo.reset()

	sender := topo.vnic(2, 1)
	// How many messages of the sender another node has heard of so far
	sent := func() int64 {
		if hp := topo.vnic(1, 2).healthOf(sender.uuid); hp != nil {
			return hp.TxMsgCount
		}
		return 0
	}
	before := sent()
	sender.post(t, "multicast", "", "string-3")
	// Only a new keep alive can raise the count
	done := func() bool {
		for _, e := range topo.serviceVnics() {
			if hp := e.healthOf(e.uuid); hp == nil || !hp.HasStats {
				return false
			}
		}
		return sent() > max(before, 0)
	}
	if !waitFor((interval+5)*time.Second, done) {
		t.Fatal("No keep alive stats of ", sender.alias, " and of every node")
	}
}
