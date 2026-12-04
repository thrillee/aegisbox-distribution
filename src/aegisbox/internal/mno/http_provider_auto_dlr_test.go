package mno

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/thrillee/aegisbox/internal/mno/http_providers"
)

// A provider that confirms delivery on accept must not send its DLR from SubmitMessage: at that
// point the segment row has no MNO message ID yet, so the DLR would find no segment and be lost.
// The DLR is sent by SendProviderAutoDLR, which the sender calls after saving the segment.
func TestSimpuOTPAutoDLRWaitsForSendProviderAutoDLR(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"otp":{"id":"otp-123","status_desc":"SENT"}},"status":200,"type":"success"}`))
	}))
	defer srv.Close()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	provider := http_providers.NewSimpuOTPProvider(http_providers.HTTPProviderConfig{
		Name: "SIMPU_OTP", BaseURL: srv.URL, APIKey: "ssk__test", Timeout: 5 * time.Second,
	}, logger)
	conn := NewHTTPProviderConnector(5, 8, provider, logger)

	dlrs := make(chan DLRInfo, 2)
	conn.RegisterDLRHandler(func(ctx context.Context, connID int32, info DLRInfo) error {
		dlrs <- info
		return nil
	})

	res, err := conn.SubmitMessage(context.Background(), PreparedMessage{
		DestinationMSISDN: "2348154396918", MessageContent: "Your code is 739204", DBSeqs: []int64{1},
	})
	if err != nil || !res.WasSubmitted || res.Segments[0].MnoMessageID == nil || *res.Segments[0].MnoMessageID != "otp-123" {
		t.Fatalf("unexpected submit result %+v err=%v", res, err)
	}

	select {
	case info := <-dlrs:
		t.Fatalf("SubmitMessage sent a DLR before the segment was saved: %+v", info)
	case <-time.After(100 * time.Millisecond):
	}

	var _ ProviderAutoDLRSender = conn
	conn.SendProviderAutoDLR(context.Background(), "otp-123")
	select {
	case info := <-dlrs:
		if info.MnoMessageID != "otp-123" || info.Status != "DELIVRD" {
			t.Fatalf("unexpected auto DLR %+v", info)
		}
	case <-time.After(time.Second):
		t.Fatal("SendProviderAutoDLR did not send a DLR")
	}
}
