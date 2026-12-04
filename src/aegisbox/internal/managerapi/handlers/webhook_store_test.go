package handlers

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/thrillee/aegisbox/internal/database"
)

const simpuOTPDLR = `{"type":"message.status.update","data":{"object":{"otp_id":"%s","status":"delivered"}}}`

func postSimpuOTP(router http.Handler, otpID string) *httptest.ResponseRecorder {
	body := strings.Replace(simpuOTPDLR, "%s", otpID, 1)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/webhooks/dlr/simpu-otp?conn_id=5", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer secret")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

func TestWebhookIsStoredAndMarkedProcessed(t *testing.T) {
	mockDB := NewMockQuerier()
	segID := int64(9660)
	ra, mnoID := int32(49), int32(8)
	mockDB.segments["cb0dd5c5"] = database.FindSegmentByMnoMessageIDRow{SegmentID: segID, MessageID: 9664, SegmentSeqn: 1, RoutingAssignmentID: &ra, RoutedMnoID: &mnoID}

	w := postSimpuOTP(setupTestRouter(NewWebhookHandler(mockDB)), "cb0dd5c5")
	assert.Equal(t, http.StatusOK, w.Code)

	require.Len(t, mockDB.storedWebhooks, 1)
	stored := mockDB.storedWebhooks[0]
	assert.Equal(t, "SIMPU_OTP", *stored.Provider)
	assert.Equal(t, int32(5), *stored.MnoConnectionID)
	assert.Contains(t, *stored.RawPayload, `"otp_id":"cb0dd5c5"`)
	assert.Contains(t, string(stored.Headers), "Content-Type")
	assert.NotContains(t, string(stored.Headers), "secret", "the Authorization header must not be stored")

	result, ok := mockDB.webhookResults[1]
	require.True(t, ok)
	assert.Equal(t, "processed", result.ProcessingStatus)
	assert.Equal(t, "cb0dd5c5", *result.MnoMessageID)
	assert.Equal(t, "delivered", *result.DlrStatus)
	assert.Equal(t, segID, *result.MessageSegmentID)
}

func TestUnmatchedWebhookIsStillStored(t *testing.T) {
	mockDB := NewMockQuerier()
	w := postSimpuOTP(setupTestRouter(NewWebhookHandler(mockDB)), "direct-api-otp")
	assert.Equal(t, http.StatusOK, w.Code)

	require.Len(t, mockDB.storedWebhooks, 1)
	result := mockDB.webhookResults[1]
	assert.Equal(t, "unmatched", result.ProcessingStatus)
	assert.Equal(t, "direct-api-otp", *result.MnoMessageID)
}

func TestUnparseableWebhookIsStoredAsParseFailed(t *testing.T) {
	mockDB := NewMockQuerier()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/webhooks/dlr/simpu-otp", bytes.NewBufferString("not json"))
	w := httptest.NewRecorder()
	setupTestRouter(NewWebhookHandler(mockDB)).ServeHTTP(w, req)
	assert.Equal(t, http.StatusBadRequest, w.Code)

	require.Len(t, mockDB.storedWebhooks, 1)
	assert.Equal(t, "not json", *mockDB.storedWebhooks[0].RawPayload)
	assert.Nil(t, mockDB.storedWebhooks[0].MnoConnectionID)
	assert.Equal(t, "parse_failed", mockDB.webhookResults[1].ProcessingStatus)
}

func TestWebhookStillProcessedWhenStoringFails(t *testing.T) {
	mockDB := NewMockQuerier()
	mockDB.storeError = errors.New("db down")
	segID := int64(1)
	mnoID := int32(8)
	mockDB.segments["otp-1"] = database.FindSegmentByMnoMessageIDRow{SegmentID: segID, RoutedMnoID: &mnoID}

	w := postSimpuOTP(setupTestRouter(NewWebhookHandler(mockDB)), "otp-1")
	assert.Equal(t, http.StatusOK, w.Code)
	_, updated := mockDB.updatedSegments[segID]
	assert.True(t, updated, "the DLR must still be applied")
	assert.Empty(t, mockDB.webhookResults)
}
