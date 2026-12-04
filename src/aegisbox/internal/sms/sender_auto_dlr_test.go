package sms

import (
	"context"
	"testing"
	"time"

	"github.com/thrillee/aegisbox/internal/database"
	"github.com/thrillee/aegisbox/internal/mno"
)

// autoDLRConnector is an HTTP provider connector whose provider confirms delivery on accept.
type autoDLRConnector struct {
	smppLikeConnector
	q     *segmentMockQuerier
	calls chan autoDLRCall
}

type autoDLRCall struct {
	id        string
	savedRows int // segment rows saved as sent when the auto DLR went out
}

func (c *autoDLRConnector) SubmitMessage(ctx context.Context, msg mno.PreparedMessage) (mno.SubmitResult, error) {
	id := "otp-123"
	res := mno.SubmitResult{WasSubmitted: true}
	for i := range msg.DBSeqs {
		res.Segments = append(res.Segments, mno.SegmentSubmitInfo{Seqn: int32(i + 1), IsSuccess: true, MnoMessageID: &id})
	}
	return res, nil
}

func (c *autoDLRConnector) SendProviderAutoDLR(ctx context.Context, mnoMessageID string) {
	c.calls <- autoDLRCall{id: mnoMessageID, savedRows: len(c.q.sentRowIDs)}
}

func TestSend_ProviderAutoDLRGoesOutAfterSegmentsAreSaved(t *testing.T) {
	mnoID := int32(8)
	q := &segmentMockQuerier{nextSegID: 9659}
	conn := &autoDLRConnector{q: q, calls: make(chan autoDLRCall, 4)}
	s := &DefaultSender{dbQueries: q, mnoConnectorProvider: fixedConnectorProvider{conn: conn}}

	// Two segments share the provider's one message ID: one DLR, sent after both rows are saved.
	if _, err := s.Send(context.Background(), database.GetMessageDetailsForSendingRow{
		ID: 9664, ServiceProviderID: 4, TotalSegments: 2, RoutedMnoID: &mnoID, OriginalSourceAddr: "SIMPU",
		ShortMessage: "Your code is 739204",
	}); err != nil {
		t.Fatal(err)
	}

	select {
	case call := <-conn.calls:
		if call.id != "otp-123" || call.savedRows != 2 {
			t.Fatalf("auto DLR %+v: want id otp-123 after 2 saved rows", call)
		}
	case <-time.After(time.Second):
		t.Fatal("no auto DLR sent")
	}
	select {
	case call := <-conn.calls:
		t.Fatalf("auto DLR sent twice for one provider message: %+v", call)
	case <-time.After(100 * time.Millisecond):
	}
}
