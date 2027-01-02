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

package vnet

import (
	"github.com/saichler/l8bus/go/overlay/health"
	"github.com/saichler/l8srlz/go/serialize/object"
	"github.com/saichler/l8types/go/ifs"
	"github.com/saichler/l8types/go/types/l8health"
	"github.com/saichler/l8types/go/types/l8system"
)

// syncPeer tells a vnet that just connected about the services of the instances on
// this vnet, and then asks it to run its elections again. The peer processes system
// messages in order, so it has the services before the elections.
func (this *VNet) syncPeer(peer ifs.IVNic) {
	for _, serviceData := range this.switchTable.services.serviceData(this.localUuids()) {
		serviceData.VnetUuid = this.vnetUuid
		data := &l8system.L8SystemMessage_ServiceData{ServiceData: serviceData}
		sysmsg := &l8system.L8SystemMessage{Action: l8system.L8SystemAction_Service_Add, Data: data}
		peer.SendMessage(this.systemMessageData(sysmsg, ifs.PATCH))
	}
	this.syncPeerHealth(peer)
	challenge, _ := this.protocol.CreateMessageFor("", ifs.SysMsg, ifs.SysAreaPrimary, ifs.P1, ifs.M_All,
		ifs.LeaderChallenge, this.vnetUuid, this.vnetUuid, object.New(nil, nil), false, false,
		this.protocol.NextMessageNumber(), ifs.NotATransaction, "", "",
		-1, -1, -1, -1, -1, 0, false, "")
	peer.SendMessage(challenge)
}

// syncPeerHealth sends a vnet that just connected the health records of the
// instances on this vnet. Only changes are sent after this, so without it the peer
// never gets what was set before the link, such as the alias and the replica.
func (this *VNet) syncPeerHealth(peer ifs.IVNic) {
	records := []*l8health.L8Health{}
	for _, uuid := range this.localUuids() {
		if hp := health.HealthOf(uuid, this.resources); hp != nil {
			records = append(records, hp)
		}
	}
	this.vnic.Unicast(peer.Resources().SysConfig().RemoteUuid, health.ServiceName,
		health.ServiceArea(this.resources), ifs.PATCH, records)
}

// localUuids are the vnicvnet and the vnics that are connected to this vnet.
func (this *VNet) localUuids() []string {
	uuids := []string{this.vnetUuid}
	for uuid := range this.switchTable.conns.allVnics() {
		uuids = append(uuids, uuid)
	}
	return uuids
}

// challengeLeaders passes a challenge of another vnet to the vnics of this vnet and
// to the vnicvnet. It never goes to another vnet.
func (this *VNet) challengeLeaders(data []byte, msg *ifs.Message) {
	for _, vnic := range this.switchTable.conns.allVnics() {
		vnic.SendMessage(data)
	}
	this.resources.Services().Handle(object.New(nil, nil), ifs.LeaderChallenge, msg, this.vnic)
}
