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
	"strings"
	"testing"
	"time"

	"github.com/saichler/l8bus/go/overlay/protocol"
	"github.com/saichler/l8bus/go/overlay/vnic"
	. "github.com/saichler/l8test/go/infra/t_resources"
	. "github.com/saichler/l8test/go/infra/t_service"
	"github.com/saichler/l8types/go/ifs"
	"github.com/saichler/l8types/go/testtypes"
)

const (
	// Runs on all the vnets and on all the vnics, and has no election, so it has no other traffic
	multicastService = "McastAll"
	// Services that a vnet is allowed to share with vnics (see NewVNet), not active in these tests
	vnetLeaderService = "L8Portal"
	vnicLeaderService = "LlmProf"
	// Lower and higher than any generated uuid, to decide who wins the election
	lowUuid1 = "00000000-0000-0000-0000-000000000001"
	lowUuid2 = "00000000-0000-0000-0000-000000000002"
	highUuid = "ffffffff-ffff-ffff-ffff-ffffffffffff"
)

var vnetPorts = []int{20000, 30000, 40000}

func activateTestService(t *testing.T, serviceName string, stateful bool, nic ifs.IVNic) *TestServiceHandler {
	sla := ifs.NewServiceLevelAgreement(&TestServiceHandler{}, serviceName, 0, stateful, nil)
	sla.SetVoter(stateful)
	sla.SetArgs(nic.Resources().SysConfig().LocalAlias)
	h, err := nic.Resources().Services().Activate(sla, nic)
	if err != nil {
		Log.Fail(t, "Failed to activate ", serviceName, ": ", err.Error())
		return nil
	}
	return h.(*TestServiceHandler)
}

// messagesOf returns how many messages of the service and action the overlay has counted.
func messagesOf(serviceName string, action ifs.Action) int {
	prefix := fmt.Sprint("\"", serviceName, "0", int(action), "\",")
	for _, line := range strings.Split(string(protocol.MsgLog.CSV()), "\n") {
		if strings.HasPrefix(line, prefix) {
			count := 0
			fmt.Sscan(strings.Trim(line[len(prefix):], "\""), &count)
			return count
		}
	}
	return 0
}

// TestVnetMulticast checks that a multicast from a vnet reaches every instance of the
// service exactly once, on vnets and on vnics, and that the vnets do not send it again.
func TestVnetMulticast(t *testing.T) {
	handlers := make(map[string]*TestServiceHandler)
	for _, port := range vnetPorts {
		nic := topo.Vnet(port).VnetVnic()
		handlers[nic.Resources().SysConfig().LocalAlias] = activateTestService(t, multicastService, false, nic)
	}
	for _, nic := range topo.AllVnics() {
		handlers[nic.Resources().SysConfig().LocalAlias] = activateTestService(t, multicastService, false, nic)
	}
	// Let the vnets tell each other about the service
	time.Sleep(time.Second * 2)

	for _, port := range vnetPorts {
		for _, h := range handlers {
			h.Reset()
		}
		handled := messagesOf(multicastService, ifs.Handle)

		err := topo.Vnet(port).VnetVnic().Multicast(multicastService, 0, ifs.POST, &testtypes.TestProto{MyString: "multicast"})
		if err != nil {
			Log.Fail(t, "Multicast from vnet ", port, " failed: ", err.Error())
			return
		}
		// Long enough for a message that is sent again to arrive again
		time.Sleep(time.Second * 2)

		for alias, h := range handlers {
			if h.PostN() != 1 {
				Log.Fail(t, "Multicast from vnet ", port, ": expected ", alias, " to get 1 message, got ", h.PostN())
			}
		}
		// The vnet sends directly to its own vnics. It handles the message for itself once, and each
		// other vnet handles one message for each of its instances: the vnet and its vnics.
		remote := 0
		for _, nic := range topo.AllVnics() {
			if int(nic.Resources().SysConfig().VnetPort) != port {
				remote++
			}
		}
		expected := 1 + (len(vnetPorts) - 1) + remote
		handled = messagesOf(multicastService, ifs.Handle) - handled
		if handled != expected {
			Log.Fail(t, "Multicast from vnet ", port, ": expected the vnets to handle ", expected, " messages, handled ", handled)
		}
	}
}

func newTestVnic(vnetPort, vnicNum int, uuid string) ifs.IVNic {
	resources, _ := CreateResources(vnetPort, vnicNum, ifs.Info_Level)
	resources.SysConfig().LocalUuid = uuid
	nic := vnic.NewVirtualNetworkInterface(resources, nil)
	nic.Resources().SysConfig().KeepAliveIntervalSeconds = 30
	nic.Start()
	nic.WaitForConnection()
	return nic
}

// checkElection activates the service on the nics, one after the other, and checks that all of
// them agree on the leader and that the election messages stop.
func checkElection(t *testing.T, serviceName, leader string, nics []ifs.IVNic) {
	for _, nic := range nics {
		activateTestService(t, serviceName, true, nic)
	}
	agreed := func() bool {
		for _, nic := range nics {
			if nic.Resources().Services().GetLeader(serviceName, 0) != leader {
				return false
			}
		}
		return true
	}
	if !WaitForCondition(agreed, 15, t, "Not all the nodes have the expected leader for "+serviceName) {
		for _, nic := range nics {
			Log.Error(nic.Resources().SysConfig().LocalAlias, " has the leader '",
				nic.Resources().Services().GetLeader(serviceName, 0), "', expected ", leader)
		}
		return
	}
	for _, nic := range nics {
		participants := len(nic.Resources().Services().GetParticipants(serviceName, 0))
		if participants != len(nics) {
			Log.Fail(t, nic.Resources().SysConfig().LocalAlias, ": expected ", len(nics), " participants, got ", participants)
		}
	}

	// Let the second round of the activation (2 seconds later) end
	time.Sleep(time.Second * 4)
	actions := []ifs.Action{ifs.ElectionRequest, ifs.ElectionResponse, ifs.LeaderAnnouncement,
		ifs.ServiceRegister, ifs.ServiceQuery}
	before := make(map[ifs.Action]int)
	for _, action := range actions {
		before[action] = messagesOf(serviceName, action)
	}
	// Two heartbeat timeouts: a node that does not get the heartbeats starts another election
	time.Sleep(time.Second * 11)
	for _, action := range actions {
		more := messagesOf(serviceName, action) - before[action]
		if more != 0 {
			Log.Fail(t, serviceName, ": ", more, " more messages of action ", int(action), " after the election ended")
		}
	}
	if !agreed() {
		Log.Fail(t, "The leader of ", serviceName, " did not stay ", leader)
	}
}

// TestVnetElection checks the elections that a vnet shares with vnics of other vnets: the
// multicasts of the vnet are its election request, announcement and heartbeats.
func TestVnetElection(t *testing.T) {
	vnetNic := topo.Vnet(20000).VnetVnic()
	low1 := newTestVnic(30000, 11, lowUuid1)
	defer low1.Shutdown()
	low2 := newTestVnic(40000, 12, lowUuid2)
	defer low2.Shutdown()
	high := newTestVnic(40000, 13, highUuid)
	defer high.Shutdown()

	done := make(chan bool, 2)
	go func() {
		defer func() { done <- true }()
		// The vnet has the highest uuid
		checkElection(t, vnetLeaderService, vnetNic.Resources().SysConfig().LocalUuid, []ifs.IVNic{low1, low2, vnetNic})
	}()
	go func() {
		defer func() { done <- true }()
		// A vnic of another vnet has the highest uuid
		checkElection(t, vnicLeaderService, highUuid, []ifs.IVNic{vnetNic, low1, high})
	}()
	<-done
	<-done
}
