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
	"testing"
	"time"

	"github.com/saichler/l8bus/go/overlay/protocol"
	"github.com/saichler/l8bus/go/overlay/vnet"
	. "github.com/saichler/l8test/go/infra/t_resources"
	"github.com/saichler/l8types/go/ifs"
	"github.com/saichler/l8types/go/testtypes"
	"github.com/saichler/l8types/go/types/l8system"
)

// claimLeader tells the vnet that the instance on the vnic is the leader, as an
// instance does when it wins an election.
func claimLeader(t *testing.T, serviceName string, nic ifs.IVNic) {
	data := &l8system.L8SystemMessage_ServiceData{ServiceData: &l8system.L8ServiceData{
		Services:    []*l8system.L8ServiceKey{{ServiceName: serviceName}},
		ServiceUuid: nic.Resources().SysConfig().LocalUuid,
		VnetUuid:    nic.Resources().SysConfig().RemoteUuid,
		Leader:      true,
	}}
	sysmsg := &l8system.L8SystemMessage{Action: l8system.L8SystemAction_Service_Add, Data: data, Publish: true}
	if err := nic.Multicast(ifs.SysMsg, ifs.SysAreaPrimary, ifs.POST, sysmsg); err != nil {
		Log.Fail(t, "Failed to claim the leadership: ", err.Error())
	}
	time.Sleep(time.Second)
}

// TestLeaderMark checks that the last instance that says it is the leader gets the
// leader messages, also when its uuid is lower than the one before, as in a failover.
func TestLeaderMark(t *testing.T) {
	const service = "LeadMark"
	protocol.Discovery_Enabled = false
	resources, _ := CreateResources(27000, -1, ifs.Info_Level)
	v := vnet.NewVNet(resources)
	v.Start()
	defer v.Shutdown()

	low := newTestVnic(27000, 41, "00000000-0000-0000-0000-000000000201")
	defer low.Shutdown()
	high := newTestVnic(27000, 42, "00000000-0000-0000-0000-000000000202")
	defer high.Shutdown()
	low.Resources().Registry().Register(&testtypes.TestProto{})
	high.Resources().Registry().Register(&testtypes.TestProto{})
	lowHandler := activateTestService(t, service, false, low)
	highHandler := activateTestService(t, service, false, high)
	time.Sleep(time.Second)

	claimLeader(t, service, high)
	claimLeader(t, service, low)

	if err := high.Leader(service, 0, ifs.POST, &testtypes.TestProto{MyString: service}); err != nil {
		Log.Fail(t, "Leader message failed: ", err.Error())
	}
	time.Sleep(time.Second)
	if lowHandler.PostN() != 1 || highHandler.PostN() != 0 {
		Log.Fail(t, "Expected the last leader to get the message, it got ", lowHandler.PostN(),
			" and the one before got ", highHandler.PostN())
	}
}
