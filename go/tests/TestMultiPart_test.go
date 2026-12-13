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

package tests

import (
	"bytes"
	"testing"
	"time"

	"github.com/saichler/l8bus/go/overlay/protocol"
	. "github.com/saichler/l8test/go/infra/t_resources"
	. "github.com/saichler/l8test/go/infra/t_service"
	"github.com/saichler/l8types/go/ifs"
	"github.com/saichler/l8types/go/testtypes"
)

// largeString is bigger than several parts, and not a multiple of MaxPartSize.
func largeString() string {
	b := make([]byte, protocol.MaxPartSize*3+12345)
	for i := range b {
		b[i] = byte('a' + i%26)
	}
	return string(b)
}

// TestMultiPartRequest sends a request larger than MaxPartSize across vnets; the
// handler echoes it, so the reply is split too.
func TestMultiPartRequest(t *testing.T) {
	protocol.MultiPartEnabled = true
	defer func() { protocol.MultiPartEnabled = false }()
	defer reset("TestMultiPartRequest")
	big := largeString()
	pb := &testtypes.TestProto{MyString: big}
	eg3_1 := topo.VnicByVnetNum(3, 1)
	eg1_2 := topo.VnicByVnetNum(1, 2)
	resp := eg3_1.Request(eg1_2.Resources().SysConfig().LocalUuid, ServiceName, 0, ifs.POST, pb, 10)
	if resp.Error() != nil {
		Log.Fail(t, resp.Error())
		return
	}
	if resp.Element().(*testtypes.TestProto).MyString != big {
		Log.Fail(t, "the reassembled reply differs from the request")
		return
	}
}

// TestMultiPartRoundRobin checks that all the parts of a round-robin request
// reach the same provider.
func TestMultiPartRoundRobin(t *testing.T) {
	protocol.MultiPartEnabled = true
	defer func() { protocol.MultiPartEnabled = false }()
	defer reset("TestMultiPartRoundRobin")
	big := largeString()
	eg3_1 := topo.VnicByVnetNum(3, 1)
	for i := 0; i < 3; i++ {
		resp := eg3_1.RoundRobinRequest(ServiceName, 0, ifs.POST, &testtypes.TestProto{MyString: big}, 10)
		if resp.Error() != nil {
			Log.Fail(t, resp.Error())
			return
		}
		if resp.Element().(*testtypes.TestProto).MyString != big {
			Log.Fail(t, "the reassembled round-robin reply differs from the request")
			return
		}
	}
}

func newPart(t *testing.T, p *protocol.Protocol, data []byte) [][]byte {
	msg := &ifs.Message{}
	msg.Init("destination-xxxxxxxxxxxxxxxxxxxxxxxxx", "svc", 0, ifs.P8, ifs.M_All, ifs.POST,
		"source-xxxxxxxxxxxxxxxxxxxxxxxxxxxxx", "vnet-xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx", data,
		true, false, 7, ifs.NotATransaction, "", "", 0, 0, 0, 0, 0, 0, false)
	if !protocol.NeedsSplit(msg) {
		t.Fatal("expected the message to need a split")
	}
	parts, err := p.CreateParts(msg)
	if err != nil {
		t.Fatal(err)
	}
	return parts
}

// TestMultiPartReassembly adds the parts out of order, with a duplicate.
func TestMultiPartReassembly(t *testing.T) {
	protocol.MultiPartEnabled = true
	defer func() { protocol.MultiPartEnabled = false }()
	vnic := topo.VnicByVnetNum(1, 1)
	p := protocol.New(vnic)
	data := []byte(largeString())
	parts := newPart(t, p, data)
	if len(parts) != 4 {
		t.Fatalf("expected 4 parts, got %d", len(parts))
	}
	order := []int{2, 0, 2, 3}
	for _, i := range order {
		msg, err := p.MessageOf(parts[i])
		if err != nil {
			t.Fatal(err)
		}
		if !msg.IsMultiPart() {
			t.Fatal("a part does not read as multi-part")
		}
		if p.AddPart(msg) != nil {
			t.Fatal("completed before all the parts arrived")
		}
	}
	msg, _ := p.MessageOf(parts[1])
	whole := p.AddPart(msg)
	if whole == nil {
		t.Fatal("not completed after all the parts arrived")
	}
	if whole.IsMultiPart() || !bytes.Equal(whole.Data(), data) || whole.Sequence() != 7 || !whole.Request() {
		t.Fatal("the reassembled message differs from the original")
	}
	if p.PartialCount() != 0 {
		t.Fatal("the partial was not removed")
	}
}

// TestMultiPartTimeout drops a message whose parts stopped arriving.
func TestMultiPartTimeout(t *testing.T) {
	protocol.MultiPartEnabled = true
	defer func() { protocol.MultiPartEnabled = false }()
	saved := protocol.PartTimeout
	protocol.PartTimeout = 300 * time.Millisecond
	defer func() { protocol.PartTimeout = saved }()

	vnic := topo.VnicByVnetNum(1, 1)
	p := protocol.New(vnic)
	parts := newPart(t, p, []byte(largeString()))
	msg, _ := p.MessageOf(parts[0])
	p.AddPart(msg)
	if p.PartialCount() != 1 {
		t.Fatal("expected one partial message")
	}
	time.Sleep(time.Second)
	if p.PartialCount() != 0 {
		t.Fatal("the partial message was not dropped after the timeout")
	}
}

// TestLargeRequestWhole sends a request larger than MaxPartSize with multi-part
// off: it goes whole across vnets, read in many TCP segments, and the echoed
// reply comes back whole.
func TestLargeRequestWhole(t *testing.T) {
	defer reset("TestLargeRequestWhole")
	if protocol.MultiPartEnabled {
		Log.Fail(t, "multi-part should be off by default")
		return
	}
	big := largeString()
	pb := &testtypes.TestProto{MyString: big}
	eg3_1 := topo.VnicByVnetNum(3, 1)
	eg1_2 := topo.VnicByVnetNum(1, 2)
	resp := eg3_1.Request(eg1_2.Resources().SysConfig().LocalUuid, ServiceName, 0, ifs.POST, pb, 10)
	if resp.Error() != nil {
		Log.Fail(t, resp.Error())
		return
	}
	if resp.Element().(*testtypes.TestProto).MyString != big {
		Log.Fail(t, "the reply differs from the request")
		return
	}
}
