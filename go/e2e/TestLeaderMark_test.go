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
	"net/url"
	"testing"
	"time"
)

// TestLeaderMark checks that the last instance that says it is the leader gets the
// leader messages, also when its uuid is lower than the one before, as in a failover.
func TestLeaderMark(t *testing.T) {
	const service = "LeadMark"
	low := newTestVnic(t, 1, "mark-low", "00000000-0000-0000-0000-000000000201")
	high := newTestVnic(t, 1, "mark-high", "00000000-0000-0000-0000-000000000202")
	low.activate(t, service, false)
	high.activate(t, service, false)
	time.Sleep(time.Second)

	for _, nic := range []*endpoint{high, low} {
		nic.must("POST", "/claim", url.Values{"service": {service}}, nil, nil)
		time.Sleep(time.Second)
	}

	result := high.send(sendSpec{Mode: "leader", Service: service, Text: service})
	if result.Error != "" {
		t.Fatal("Leader message failed: ", result.Error)
	}
	time.Sleep(time.Second)
	if l, h := low.counters(service, 0).Post, high.counters(service, 0).Post; l != 1 || h != 0 {
		t.Fatal("Expected the last leader to get the message, it got ", l, " and the one before got ", h)
	}
}
