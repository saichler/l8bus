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

const forwardPort = 24000

// TestVnetForward checks that a message without a destination, once a vnet forwarded
// it to another vnet, is delivered there and not sent on. The sender's vnet has no
// instance of the services, the two other vnets have one each. Each vnet picks the
// instance in its own order, so with enough services a vnet that does not prefer its
// own instance is found to send some of the messages on.
func TestVnetForward(t *testing.T) {
	vnets := []*endpoint{}
	for v := 1; v <= vnetCount; v++ {
		vnets = append(vnets, newTestVnet(t, v, "fwd-vnet", forwardPort))
	}
	connectVnets(t, vnets, forwardPort)

	nics := []*endpoint{}
	for v := 1; v <= vnetCount; v++ {
		uuid := fmt.Sprintf("00000000-0000-0000-0000-0000000001%02d", v)
		nics = append(nics, newVnicOf(t, v, forwardPort, fmt.Sprint("fwd-", v), uuid))
	}

	services := make([]string, 16)
	for i := range services {
		services[i] = fmt.Sprint("Fwd", i)
		for _, nic := range nics[1:] {
			nic.activate(t, services[i], false)
		}
	}
	// Let the vnets tell each other about the services
	time.Sleep(2 * time.Second)

	handled := make(map[string]int)
	for _, service := range services {
		handled[service] = topo.messages(service, actionHandle)
		result := nics[0].send(sendSpec{Mode: "unicast", Service: service, Text: service})
		if result.Error != "" {
			t.Error("Unicast to ", service, " failed: ", result.Error)
		}
	}
	// Long enough for a message that is sent on to be handled again
	time.Sleep(2 * time.Second)

	delivered := 0
	for _, service := range services {
		for _, nic := range nics[1:] {
			delivered += nic.counters(service, 0).Post
		}
		// Once by the sender's vnet and once by the vnet of the instance
		if hops := topo.messages(service, actionHandle) - handled[service]; hops != 2 {
			t.Error(service, ": expected the vnets to handle the message 2 times, handled it ", hops)
		}
	}
	if delivered != len(services) {
		t.Error("Expected ", len(services), " messages to be delivered, got ", delivered)
	}
}
