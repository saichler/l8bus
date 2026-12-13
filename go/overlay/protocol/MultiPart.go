/*
© 2025 Sharon Aicler (saichler@gmail.com)

Layer 8 Ecosystem is licensed under the Apache License, Version 2.0.
You may obtain a copy of the License at:

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

// MultiPart.go splits a message whose data is larger than MaxPartSize into
// parts, and reassembles the parts at the destination. A message that is not
// too large is not touched.

package protocol

import (
	"bytes"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/saichler/l8types/go/ifs"
)

// MaxPartSize is the largest data a message carries; a larger message is split.
const MaxPartSize = 512 * 1024

// PartTimeout drops a message when none of its parts arrived for this long,
// e.g. its sender's connection broke mid-transfer.
var PartTimeout = 30 * time.Second

// MultiPartEnabled turns splitting of large messages on. While it is off, every
// message is sent whole, as before multi-part; received parts are still
// reassembled.
var MultiPartEnabled = false

// NeedsSplit reports whether msg is sent as parts: only when multi-part is on
// and its data is larger than MaxPartSize.
func NeedsSplit(msg *ifs.Message) bool {
	return MultiPartEnabled && len(msg.Data()) > MaxPartSize
}

// CreateParts marshals msg as parts of at most MaxPartSize data each. Every part
// is a clone of msg, so it keeps the routing, sequence and transaction fields.
func (this *Protocol) CreateParts(msg *ifs.Message) ([][]byte, error) {
	data := msg.Data()
	id := this.partIds.Add(1)
	count := (len(data) + MaxPartSize - 1) / MaxPartSize
	result := make([][]byte, 0, count)
	for i := 0; i < count; i++ {
		end := (i + 1) * MaxPartSize
		if end > len(data) {
			end = len(data)
		}
		part := msg.Clone()
		part.SetData(data[i*MaxPartSize : end])
		part.SetMultiPart(id, uint16(i), uint16(count))
		b, err := part.Marshal(nil, this.vnic.Resources())
		if err != nil {
			return nil, err
		}
		result = append(result, b)
	}
	return result, nil
}

// partial collects the parts of one message, under its own lock.
type partial struct {
	mtx      sync.Mutex
	data     [][]byte // the data of each part, by index
	received int
	lastPart atomic.Int64 // when the latest part arrived, unix nanoseconds
}

// partialOf returns the message's partial, creating it on its first part, and
// starts the sweeper with the first partial. partsMtx is held only for this.
func (this *Protocol) partialOf(key string, count uint16) *partial {
	this.partsMtx.Lock()
	defer this.partsMtx.Unlock()
	p, ok := this.partials[key]
	if !ok {
		p = &partial{data: make([][]byte, count)}
		p.lastPart.Store(time.Now().UnixNano())
		this.partials[key] = p
		if !this.sweeping {
			this.sweeping = true
			go this.sweepPartials()
		}
	}
	return p
}

// removePartial removes a completed message's partial.
func (this *Protocol) removePartial(key string) {
	this.partsMtx.Lock()
	delete(this.partials, key)
	this.partsMtx.Unlock()
}

// sweepPartials drops a message when none of its parts arrived for PartTimeout.
// It runs only while there are partial messages.
func (this *Protocol) sweepPartials() {
	ticker := time.NewTicker(PartTimeout / 3)
	defer ticker.Stop()
	for range ticker.C {
		now := time.Now().UnixNano()
		this.partsMtx.Lock()
		for k, p := range this.partials {
			if now-p.lastPart.Load() > int64(PartTimeout) {
				delete(this.partials, k)
				this.vnic.Resources().Logger().Warning("dropped a partial message ", k,
					": no part for ", PartTimeout.String())
			}
		}
		if len(this.partials) == 0 {
			this.sweeping = false
			this.partsMtx.Unlock()
			return
		}
		this.partsMtx.Unlock()
	}
}

// PartialCount returns how many messages are waiting for parts.
func (this *Protocol) PartialCount() int {
	this.partsMtx.Lock()
	defer this.partsMtx.Unlock()
	return len(this.partials)
}

// AddPart adds one received part. It returns nil until all the parts of the
// message arrived, then the whole message with the parts' data joined.
func (this *Protocol) AddPart(msg *ifs.Message) *ifs.Message {
	key := msg.Source() + strconv.FormatUint(uint64(msg.Mp_Id()), 10)
	p := this.partialOf(key, msg.Mp_Count())

	p.mtx.Lock()
	index := int(msg.Mp_Index())
	if index >= len(p.data) || p.data[index] != nil {
		p.mtx.Unlock()
		return nil // out of range or a duplicate
	}
	p.data[index] = msg.Data()
	p.received++
	p.lastPart.Store(time.Now().UnixNano())
	complete := p.received == len(p.data)
	p.mtx.Unlock()

	if !complete {
		return nil
	}
	// Only the goroutine that added the last part gets here, so the partial is
	// no longer written and needs no lock to read. Every part carries the same
	// fields, so the last part is the template for the whole message.
	this.removePartial(key)
	msg.SetData(bytes.Join(p.data, nil))
	msg.SetMultiPart(0, 0, 0)
	return msg
}
