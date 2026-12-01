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

package health

import (
	"errors"
	"os"
	"strconv"
	"strings"

	"github.com/saichler/l8types/go/ifs"
)

// ReplicaOf returns the replica number in a StatefulSet pod hostname, which is
// the number after the last "-": "my-service-1" is replica "1". The number must
// be 0-255, because a message carries it in one byte.
func ReplicaOf(hostname string) (string, error) {
	index := strings.LastIndex(hostname, "-")
	if index == -1 {
		return "", errors.New("No replica number in hostname '" + hostname + "'")
	}
	replica, err := strconv.ParseUint(hostname[index+1:], 10, 8)
	if err != nil {
		return "", errors.New("No replica number from 0 to 255 in hostname '" + hostname + "'")
	}
	return strconv.FormatUint(replica, 10), nil
}

// SetReplicaFromHostname sets this node's replica number from its hostname.
// Only programs that need a replica number call it, before they connect, and
// they must not start if it returns an error.
func SetReplicaFromHostname(r ifs.IResources) error {
	hostname, err := os.Hostname()
	if err != nil {
		return err
	}
	replica, err := ReplicaOf(hostname)
	if err != nil {
		return err
	}
	r.SysConfig().Replica = replica
	return nil
}
