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

	. "github.com/saichler/l8test/go/infra/t_resources"
	. "github.com/saichler/l8test/go/infra/t_service"
	"github.com/saichler/l8types/go/ifs"
)

// leaderArea is the service area whose leader the topology setup waits for
const leaderArea = byte(1)

// agreedLeader returns the leader of the test service if every given node knows
// the same one, it is one of them, and they are all its participants.
func agreedLeader(nics []ifs.IVNic) string {
	leader := nics[0].Resources().Services().GetLeader(ServiceName, leaderArea)
	found := false
	for _, nic := range nics {
		services := nic.Resources().Services()
		if services.GetLeader(ServiceName, leaderArea) != leader ||
			len(services.GetParticipants(ServiceName, leaderArea)) != len(nics) {
			return ""
		}
		found = found || nic.Resources().SysConfig().LocalUuid == leader
	}
	if !found {
		return ""
	}
	return leader
}

func serviceNics() []ifs.IVNic {
	result := []ifs.IVNic{}
	for vnetNum := 1; vnetNum <= 3; vnetNum++ {
		for vnicNum := 1; vnicNum <= 3; vnicNum++ {
			result = append(result, topo.VnicByVnetNum(vnetNum, vnicNum))
		}
	}
	return result
}

func TestLeader(t *testing.T) {
	defer reset("TestLeader")

	all := serviceNics()
	before := ""
	// An earlier test may have just renewed a node
	if !WaitForCondition(func() bool {
		before = agreedLeader(all)
		return before != ""
	}, 20, t, "The nodes do not agree on a leader") {
		return
	}
	vnetNum, vnicNum := 0, 0
	survivors := []ifs.IVNic{}
	for i, nic := range all {
		if nic.Resources().SysConfig().LocalUuid == before {
			vnetNum, vnicNum = i/3+1, i%3+1
		} else {
			survivors = append(survivors, nic)
		}
	}

	topo.VnicByVnetNum(vnetNum, vnicNum).Shutdown()
	defer func() {
		topo.RenewVnic(vnetNum, vnicNum)
		WaitForCondition(func() bool { return agreedLeader(serviceNics()) != "" }, 20, t,
			"The nodes did not agree on a leader after the old one returned")
	}()

	WaitForCondition(func() bool {
		leader := agreedLeader(survivors)
		return leader != "" && leader != before
	}, 20, t, "Expected the other nodes to agree on a new leader")
}
