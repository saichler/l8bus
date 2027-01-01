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

package tests

import (
	"fmt"
	"testing"
	"time"

	"github.com/saichler/l8bus/go/overlay/protocol"
	"github.com/saichler/l8bus/go/overlay/vnet"
	. "github.com/saichler/l8test/go/infra/t_resources"
	. "github.com/saichler/l8test/go/infra/t_service"
	"github.com/saichler/l8types/go/ifs"
	"github.com/saichler/l8types/go/testtypes"
)

var forwardPorts = []int{24000, 25000, 26000}

// TestVnetForward checks that a message without a destination, once a vnet forwarded
// it to another vnet, is delivered there and not sent on. The sender's vnet has no
// instance of the services, the two other vnets have one each. Each vnet picks the
// instance in its own order, so with enough services a vnet that does not prefer its
// own instance is found to send some of the messages on.
func TestVnetForward(t *testing.T) {
	protocol.Discovery_Enabled = false
	vnets := make([]*vnet.VNet, 0, len(forwardPorts))
	for _, port := range forwardPorts {
		resources, _ := CreateResources(port, -1, ifs.Info_Level)
		v := vnet.NewVNet(resources)
		v.Start()
		defer v.Shutdown()
		vnets = append(vnets, v)
	}
	for i := 0; i < len(vnets)-1; i++ {
		for j := i + 1; j < len(vnets); j++ {
			if err := vnets[i].ConnectNetworks("127.0.0.1", uint32(forwardPorts[j])); err != nil {
				Log.Fail(t, "Failed to connect the vnets: ", err.Error())
				return
			}
		}
	}

	nics := make([]ifs.IVNic, 0, len(forwardPorts))
	for i, port := range forwardPorts {
		nic := newTestVnic(port, 31, fmt.Sprintf("00000000-0000-0000-0000-0000000001%02d", i))
		nic.Resources().Registry().Register(&testtypes.TestProto{})
		defer nic.Shutdown()
		nics = append(nics, nic)
	}

	services := make([]string, 16)
	handlers := make([]*TestServiceHandler, 0, len(services)*2)
	for i := range services {
		services[i] = fmt.Sprint("Fwd", i)
		for _, nic := range nics[1:] {
			handlers = append(handlers, activateTestService(t, services[i], false, nic))
		}
	}
	// Let the vnets tell each other about the services
	time.Sleep(time.Second * 2)

	handled := make(map[string]int)
	for _, service := range services {
		handled[service] = messagesOf(service, ifs.Handle)
		if err := nics[0].Unicast("", service, 0, ifs.POST, &testtypes.TestProto{MyString: service}); err != nil {
			Log.Fail(t, "Unicast to ", service, " failed: ", err.Error())
		}
	}
	// Long enough for a message that is sent on to be handled again
	time.Sleep(time.Second * 2)

	delivered := 0
	for _, h := range handlers {
		delivered += h.PostN()
	}
	if delivered != len(services) {
		Log.Fail(t, "Expected ", len(services), " messages to be delivered, got ", delivered)
	}
	for _, service := range services {
		// Once by the sender's vnet and once by the vnet of the instance
		if hops := messagesOf(service, ifs.Handle) - handled[service]; hops != 2 {
			Log.Fail(t, service, ": expected the vnets to handle the message 2 times, handled it ", hops)
		}
	}
}
