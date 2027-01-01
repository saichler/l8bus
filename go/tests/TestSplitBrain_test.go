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

const (
	// S1 runs on every vnic, S2 only on two vnics that do not win the election
	splitS1    = "SplitS1"
	splitS2    = "SplitS2"
	splitGroup = "SplitGrp"
)

var splitPorts = []int{21000, 22000, 23000}

func activateInGroup(t *testing.T, serviceName string, nic ifs.IVNic) *TestServiceHandler {
	sla := ifs.NewServiceLevelAgreement(&TestServiceHandler{}, serviceName, 0, true, nil)
	sla.SetServiceGroup(splitGroup)
	sla.SetArgs(nic.Resources().SysConfig().LocalAlias)
	h, err := nic.Resources().Services().Activate(sla, nic)
	if err != nil {
		Log.Fail(t, "Failed to activate ", serviceName, ": ", err.Error())
		return nil
	}
	return h.(*TestServiceHandler)
}

// leadersOf describes the group leader and the participants that each vnic sees.
func leadersOf(nics []ifs.IVNic, serviceName string) string {
	result := ""
	for _, nic := range nics {
		services := nic.Resources().Services()
		result += fmt.Sprint("\n ", nic.Resources().SysConfig().LocalAlias,
			" leader=", services.GetLeader(serviceName, 0),
			" participants=", len(services.GetParticipants(serviceName, 0)))
	}
	return result
}

// checkLeaderRequests sends a Leader message from every vnic and checks that one
// instance handles all of them: the expected one, if there is one.
func checkLeaderRequests(t *testing.T, serviceName string, nics []ifs.IVNic,
	handlers map[string]*TestServiceHandler, expected string) {
	for _, h := range handlers {
		h.Reset()
	}
	for _, nic := range nics {
		err := nic.Leader(serviceName, 0, ifs.POST, &testtypes.TestProto{MyString: serviceName})
		if err != nil {
			Log.Fail(t, "Leader message for ", serviceName, " failed: ", err.Error())
		}
	}
	total := func() int {
		sum := 0
		for _, h := range handlers {
			sum += h.PostN()
		}
		return sum
	}
	WaitForCondition(func() bool { return total() >= len(nics) }, 10, t,
		"Not all the Leader messages for "+serviceName+" arrived")
	for alias, h := range handlers {
		if h.PostN() != 0 && h.PostN() != len(nics) {
			Log.Fail(t, serviceName, ": ", alias, " handled ", h.PostN(), " of ", len(nics), " Leader messages")
		}
		if expected == alias && h.PostN() != len(nics) {
			Log.Fail(t, serviceName, ": expected the leader ", alias, " to handle all the Leader messages, handled ", h.PostN())
		}
	}
}

// TestSplitBrain activates services while the vnets are not connected, so the
// instances behind each vnet elect their own leader, and checks that connecting
// the vnets leaves one leader for the group.
func TestSplitBrain(t *testing.T) {
	protocol.Discovery_Enabled = false
	vnets := make([]*vnet.VNet, 0, len(splitPorts))
	for _, port := range splitPorts {
		resources, _ := CreateResources(port, -1, ifs.Info_Level)
		v := vnet.NewVNet(resources)
		v.Start()
		defer v.Shutdown()
		vnets = append(vnets, v)
	}

	// Two vnics behind each vnet. Their uuids rise, so the last one wins.
	nics := make([]ifs.IVNic, 0, len(splitPorts)*2)
	for i, port := range splitPorts {
		for j := 1; j <= 2; j++ {
			uuid := fmt.Sprintf("00000000-0000-0000-0000-0000000000%d%d", i+1, j)
			nic := newTestVnic(port, 20+j, uuid)
			nic.Resources().Registry().Register(&testtypes.TestProto{})
			defer nic.Shutdown()
			nics = append(nics, nic)
		}
	}
	s1 := make(map[string]*TestServiceHandler)
	s2 := make(map[string]*TestServiceHandler)
	for i, nic := range nics {
		alias := nic.Resources().SysConfig().LocalAlias
		s1[alias] = activateInGroup(t, splitS1, nic)
		if i == 1 || i == 3 {
			s2[alias] = activateInGroup(t, splitS2, nic)
		}
	}

	// Each vnet has its own leader
	split := func() bool {
		for i, nic := range nics {
			own := nics[i/2*2+1].Resources().SysConfig().LocalUuid
			if nic.Resources().Services().GetLeader(splitS1, 0) != own {
				return false
			}
		}
		return true
	}
	if !WaitForCondition(split, 20, t, "Each vnet should have its own leader before they are connected") {
		Log.Error(leadersOf(nics, splitS1))
		return
	}
	// Let the second round of the activation (2 seconds later) end
	time.Sleep(time.Second * 4)

	for i := 0; i < len(vnets)-1; i++ {
		for j := i + 1; j < len(vnets); j++ {
			if err := vnets[i].ConnectNetworks("127.0.0.1", uint32(splitPorts[j])); err != nil {
				Log.Fail(t, "Failed to connect the vnets: ", err.Error())
				return
			}
		}
	}

	winner := nics[len(nics)-1]
	merged := func() bool {
		for _, nic := range nics {
			services := nic.Resources().Services()
			if services.GetLeader(splitS1, 0) != winner.Resources().SysConfig().LocalUuid ||
				len(services.GetParticipants(splitS1, 0)) != len(nics) {
				return false
			}
		}
		return true
	}
	if !WaitForCondition(merged, 30, t, "The instances did not agree on one leader after the vnets connected") {
		Log.Error(leadersOf(nics, splitS1))
		return
	}
	// Let the leader messages of the elections reach all the vnets
	time.Sleep(time.Second * 2)

	checkLeaderRequests(t, splitS1, nics, s1, winner.Resources().SysConfig().LocalAlias)
	checkLeaderRequests(t, splitS2, nics, s2, "")
	if !merged() {
		Log.Fail(t, "The leader did not stay: ", leadersOf(nics, splitS1))
	}
}
