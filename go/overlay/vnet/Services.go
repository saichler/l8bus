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
	"math"
	"strings"
	"sync"
	"time"

	"github.com/saichler/l8types/go/ifs"
	"github.com/saichler/l8types/go/types/l8system"
)

// electedLeader is kept instead of the registration time for the elected leader of
// a service: it is before any time, so M_Leader selects it.
const electedLeader = int64(0)

// Services manages service registration and discovery for the VNet.
// It tracks services by name, area, and UUID, supporting various multicast modes
// for service selection (proximity, local, leader, round-robin, all).
type Services struct {
	services *sync.Map
	// localInstances are the instances of the services that are on this vnet
	localInstances *sync.Map
	routeTable     *RouteTable
	roundrobin     *sync.Map
}

// newServices creates a new Services manager with the given route table.
func newServices(routeTable *RouteTable) *Services {
	return &Services{services: &sync.Map{}, localInstances: &sync.Map{}, routeTable: routeTable, roundrobin: &sync.Map{}}
}

// addServices registers the services of a node for discovery.
// An elected leader replaces the current leader of each service. exchange is set for
// the services that a new vnet link exchanges.
func (this *Services) addServices(data *l8system.L8ServiceData, exchange bool) {
	for _, service := range data.Services {
		leader := data.Leader
		// A leader that another vnet had before it connected: where this vnet has one
		// too, the higher uuid keeps the mark, so both vnets end with the same one
		if leader && exchange &&
			this.leaderOf(service.ServiceName, byte(service.ServiceArea)) > data.ServiceUuid {
			leader = false
		}
		this.addService(service.ServiceName, byte(service.ServiceArea), data.ServiceUuid, leader)
		if data.VnetUuid == this.routeTable.vnetUuid {
			this.addLocalInstance(service.ServiceName, byte(service.ServiceArea), data.ServiceUuid)
		}
	}
}

// leaderOf returns the instance that has the leader mark of the service, or an empty string.
func (this *Services) leaderOf(serviceName string, area byte) string {
	for uuid, registered := range this.serviceUuids(serviceName, area) {
		if registered == electedLeader {
			return uuid
		}
	}
	return ""
}

// serviceData lists the services of the instances, with their leader marks. A message
// has one mark for all its services, so an instance can have two.
func (this *Services) serviceData(uuids []string) []*l8system.L8ServiceData {
	result := make([]*l8system.L8ServiceData, 0)
	for _, uuid := range uuids {
		byMark := map[bool]*l8system.L8ServiceData{}
		this.services.Range(func(name, areas interface{}) bool {
			areas.(*sync.Map).Range(func(area, instances interface{}) bool {
				registered, ok := instances.(*sync.Map).Load(uuid)
				if !ok {
					return true
				}
				leader := registered.(int64) == electedLeader
				data, ok := byMark[leader]
				if !ok {
					data = &l8system.L8ServiceData{ServiceUuid: uuid, Leader: leader}
					byMark[leader] = data
					result = append(result, data)
				}
				data.Services = append(data.Services, &l8system.L8ServiceKey{
					ServiceName: name.(string), ServiceArea: int32(area.(byte))})
				return true
			})
			return true
		})
	}
	return result
}

// addLocalInstance registers an instance of a service that is on this vnet.
func (this *Services) addLocalInstance(serviceName string, area byte, uuid string) {
	m1, _ := this.localInstances.LoadOrStore(serviceName, &sync.Map{})
	m2, _ := m1.(*sync.Map).LoadOrStore(area, &sync.Map{})
	m2.(*sync.Map).Store(uuid, true)
}

// localInstanceFor returns an instance of the service that is on this vnet and is not
// the source, or an empty string if there is none.
func (this *Services) localInstanceFor(serviceName string, area byte, source string) string {
	m1, ok := this.localInstances.Load(serviceName)
	if !ok {
		return ""
	}
	m2, ok := m1.(*sync.Map).Load(area)
	if !ok {
		return ""
	}
	result := ""
	m2.(*sync.Map).Range(func(key, value interface{}) bool {
		if key.(string) != source {
			result = key.(string)
			return false
		}
		return true
	})
	return result
}

// addService registers one service with its name, area, and UUID.
func (this *Services) addService(serviceName string, area byte, uuid string, leader bool) {
	m1, ok := this.services.Load(serviceName)
	if !ok {
		m1 = &sync.Map{}
		this.services.Store(serviceName, m1)
	}
	m2, ok := m1.(*sync.Map).Load(area)
	if !ok {
		m2 = &sync.Map{}
		m1.(*sync.Map).Store(area, m2)
	}
	instances := m2.(*sync.Map)
	now := time.Now().UnixMilli()
	if leader {
		instances.Range(func(key, value interface{}) bool {
			if value.(int64) == electedLeader && key.(string) != uuid {
				instances.Store(key, now)
			}
			return true
		})
		instances.Store(uuid, electedLeader)
		return
	}
	if registered, ok := instances.Load(uuid); ok && registered.(int64) == electedLeader {
		return
	}
	instances.Store(uuid, now)
}

// removeService unregisters services matching the UUIDs in the removed map.
func (this *Services) removeService(removed map[string]string) {
	for uuid, _ := range removed {
		removeInstance(this.services, uuid)
		removeInstance(this.localInstances, uuid)
	}
}

// removeInstance removes the instance from all the services in the map.
func removeInstance(services *sync.Map, uuid string) {
	services.Range(func(key, value interface{}) bool {
		m1 := value.(*sync.Map)
		m1.Range(func(key, value interface{}) bool {
			m2 := value.(*sync.Map)
			m2.Delete(uuid)
			return true
		})
		return true
	})
}

// serviceUuids returns all service UUIDs for a given service name and area, with their registration timestamps.
func (this *Services) serviceUuids(serviceName string, serviceArea byte) map[string]int64 {
	m1, ok := this.services.Load(serviceName)
	if !ok {
		return map[string]int64{}
	}
	m2, ok := m1.(*sync.Map).Load(serviceArea)
	if !ok {
		return map[string]int64{}
	}

	result := make(map[string]int64)
	m2.(*sync.Map).Range(func(key, value interface{}) bool {
		result[key.(string)] = value.(int64)
		return true
	})

	return result
}

// serviceFor selects a service UUID based on the multicast mode:
// M_Proximity: prefer services on the same VNet as source
// M_Local: prefer service matching the source UUID
// M_Leader: select the elected leader, or the earliest registered service until there is one
// M_RoundRobin: distribute requests across services in rotation
// M_All: select any available service
// Every vnet that gets the message selects again, so each mode prefers a local instance
// where another vnet may select differently. Otherwise vnets send it to each other forever.
func (this *Services) serviceFor(serviceName string, serviceArea byte, source, sourceVnet string, mode ifs.MulticastMode) string {
	m1, ok := this.services.Load(serviceName)
	if !ok {
		return ""
	}
	m2, ok := m1.(*sync.Map).Load(serviceArea)
	if !ok {
		return ""
	}
	result := ""
	switch mode {
	case ifs.M_Proximity:
		vnetOfSource, _ := this.routeTable.vnetOf(source)
		found := false
		m2.(*sync.Map).Range(func(key, value interface{}) bool {
			k := key.(string)
			result = k // make sure if there is a service,use it anyway even if there is no proximity
			v, _ := this.routeTable.vnetOf(k)
			if v == vnetOfSource {
				found = true
				return false
			}
			return true
		})
		// None on the vnet of the source, prefer one that is on this vnet
		if !found {
			local := this.localInstanceFor(serviceName, serviceArea, source)
			if local != "" {
				return local
			}
		}
	case ifs.M_Local:
		found := false
		m2.(*sync.Map).Range(func(key, value interface{}) bool {
			k := key.(string)
			result = k // make sure if there is a service,use it anyway
			if k == source {
				found = true
				return false
			}
			return true
		})
		// The source does not have the service, prefer an instance that is on this vnet
		if !found {
			local := this.localInstanceFor(serviceName, serviceArea, source)
			if local != "" {
				return local
			}
		}
	case ifs.M_Leader:
		minTime := int64(math.MaxInt64)
		m2.(*sync.Map).Range(func(key, value interface{}) bool {
			k := key.(string)
			v := value.(int64)
			if v < minTime {
				result = k
				minTime = v
			} else if v == minTime {
				if strings.Compare(result, k) == -1 {
					result = k
				}
			}
			return true
		})
		// Without an elected leader, the vnets may not agree on the earliest one. The vnet
		// of the source selected this vnet, so prefer an instance that is on it.
		if minTime != electedLeader && sourceVnet != this.routeTable.vnetUuid {
			local := this.localInstanceFor(serviceName, serviceArea, source)
			if local != "" {
				return local
			}
		}
	case ifs.M_RoundRobin:
		// The vnet of the source did the rotation and selected this vnet
		if sourceVnet != this.routeTable.vnetUuid {
			local := this.localInstanceFor(serviceName, serviceArea, source)
			if local != "" {
				return local
			}
		}
		svR, ok := this.roundrobin.Load(serviceName)
		if !ok {
			svR = &sync.Map{}
			this.roundrobin.Store(serviceName, svR)
		}
		rrS := svR.(*sync.Map)
		found := false
		m2.(*sync.Map).Range(func(key, value interface{}) bool {
			k := key.(string)
			result = k // make sure we have a result in anyway
			_, ok = rrS.Load(k)
			if !ok {
				rrS.Store(k, true)
				found = true
				return false
			}
			return true
		})
		if !found {
			rrS.Clear()
			rrS.Store(result, true)
		}
	case ifs.M_All:
		fallthrough
	default:
		result = this.localInstanceFor(serviceName, serviceArea, source)
		if result != "" {
			return result
		}
		m2.(*sync.Map).Range(func(key, value interface{}) bool {
			k := key.(string)
			result = k // make sure if there is a service,use it anyway
			if k != source {
				result = k
				return false
			}
			return true
		})
	}
	if result == "" {
	}
	return result
}
