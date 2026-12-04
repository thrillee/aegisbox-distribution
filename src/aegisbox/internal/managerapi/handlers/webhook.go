package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/thrillee/aegisbox/internal/database"
	"github.com/thrillee/aegisbox/internal/mno"
)

// WebhookHandler handles DLR webhooks from HTTP MNO providers
type WebhookHandler struct {
	dbQueries    database.Querier
	configLoader *mno.ProviderConfigLoader
	logger       *slog.Logger
}

// NewWebhookHandler creates a new webhook handler instance
func NewWebhookHandler(q database.Querier) *WebhookHandler {
	logger := slog.Default()
	return &WebhookHandler{
		dbQueries:    q,
		configLoader: mno.NewProviderConfigLoader(q, logger),
		logger:       logger,
	}
}

// HandleProviderWebhook is a provider-agnostic webhook handler
// It determines the provider from the "provider" query parameter and delegates parsing
func (h *WebhookHandler) HandleProviderWebhook(c *gin.Context) {
	h.handleWebhook(c, c.Query("provider"))
}

// handleWebhook stores the webhook as received, then parses it with the provider's parser and
// applies the DLR to its segment, recording the outcome on the stored row.
func (h *WebhookHandler) handleWebhook(c *gin.Context, providerName string) {
	ctx := c.Request.Context()

	h.logger.InfoContext(ctx, "Received DLR webhook",
		"provider", providerName,
		"conn_id", c.Query("conn_id"),
		"remote_addr", c.ClientIP())

	rawID := h.storeWebhook(c, providerName)

	if providerName == "" {
		h.logger.WarnContext(ctx, "Webhook received without provider parameter")
		h.recordWebhookResult(ctx, rawID, webhookOutcome{status: "rejected", note: "no provider parameter"})
		c.JSON(http.StatusBadRequest, gin.H{"error": "provider parameter is required"})
		return
	}

	// Parse DLR based on provider
	messageID, status, err := h.parseDLRByProvider(ctx, providerName, c.Request)
	if err != nil {
		h.logger.ErrorContext(ctx, "Failed to parse DLR webhook",
			"provider", providerName,
			"error", err)
		h.recordWebhookResult(ctx, rawID, webhookOutcome{status: "parse_failed", note: err.Error()})
		c.JSON(http.StatusBadRequest, gin.H{"error": "failed to parse webhook", "details": err.Error()})
		return
	}

	if messageID == "" {
		h.logger.WarnContext(ctx, "DLR webhook contained no message ID",
			"provider", providerName)
		h.recordWebhookResult(ctx, rawID, webhookOutcome{status: "no_message_id", dlrStatus: status})
		c.JSON(http.StatusBadRequest, gin.H{"error": "no message ID in webhook"})
		return
	}

	// Process the DLR using common logic
	h.processDLR(c, rawID, messageID, status)
}

// webhookOutcome is what processing a stored webhook led to.
type webhookOutcome struct {
	status       string
	note         string
	mnoMessageID string
	dlrStatus    string
	segmentID    *int64
}

// sensitiveWebhookHeaders are not stored with a webhook.
var sensitiveWebhookHeaders = map[string]bool{
	"authorization": true, "cookie": true, "proxy-authorization": true, "x-api-key": true,
}

// storeWebhook saves the webhook request as received into delivery_reports_raw and restores the
// body for parsing. It returns the stored row's ID, or 0 if it could not be stored: storing is a
// record for checking DLRs later and never stops the DLR from being processed.
func (h *WebhookHandler) storeWebhook(c *gin.Context, providerName string) int64 {
	ctx := c.Request.Context()

	var body []byte
	if c.Request.Body != nil {
		var err error
		body, err = io.ReadAll(c.Request.Body)
		c.Request.Body.Close()
		c.Request.Body = io.NopCloser(bytes.NewReader(body))
		if err != nil {
			h.logger.ErrorContext(ctx, "Failed to read webhook body for storing", "error", err)
			return 0
		}
	}

	headers := map[string]string{}
	for name, values := range c.Request.Header {
		if sensitiveWebhookHeaders[strings.ToLower(name)] {
			continue
		}
		headers[name] = strings.Join(values, ", ")
	}
	headersJSON, _ := json.Marshal(headers)

	var connID *int32
	if v, err := strconv.ParseInt(c.Query("conn_id"), 10, 32); err == nil {
		id := int32(v)
		connID = &id
	}
	payload := string(body)
	path := c.Request.URL.RequestURI()
	remote := c.ClientIP()
	params := database.InsertDeliveryReportRawParams{
		MnoConnectionID: connID,
		RequestPath:     &path,
		RemoteAddr:      &remote,
		Headers:         headersJSON,
		RawPayload:      &payload,
	}
	if providerName != "" {
		params.Provider = &providerName
	}

	id, err := h.dbQueries.InsertDeliveryReportRaw(ctx, params)
	if err != nil && connID != nil {
		// A conn_id that names no connection fails the foreign key: keep the webhook without it.
		params.MnoConnectionID = nil
		id, err = h.dbQueries.InsertDeliveryReportRaw(ctx, params)
	}
	if err != nil {
		h.logger.ErrorContext(ctx, "Failed to store webhook", "provider", providerName, "error", err)
		return 0
	}
	return id
}

// recordWebhookResult saves what processing a stored webhook led to. Failures are only logged.
func (h *WebhookHandler) recordWebhookResult(ctx context.Context, rawID int64, o webhookOutcome) {
	if rawID == 0 {
		return
	}
	params := database.UpdateDeliveryReportRawResultParams{
		ID:               rawID,
		ProcessingStatus: o.status,
		MessageSegmentID: o.segmentID,
	}
	if o.note != "" {
		params.ProcessingNote = &o.note
	}
	if o.mnoMessageID != "" {
		params.MnoMessageID = &o.mnoMessageID
	}
	if o.dlrStatus != "" {
		params.DlrStatus = &o.dlrStatus
	}
	if err := h.dbQueries.UpdateDeliveryReportRawResult(ctx, params); err != nil {
		h.logger.ErrorContext(ctx, "Failed to record webhook result", "raw_id", rawID, "error", err)
	}
}

// parseDLRByProvider parses the webhook based on the provider type
// It loads the provider configuration from the database including API keys
func (h *WebhookHandler) parseDLRByProvider(ctx context.Context, providerName string, req *http.Request) (messageID, status string, err error) {
	// Load provider from database with full configuration (including API keys)
	provider, err := h.configLoader.GetProviderByName(ctx, providerName)
	if err != nil {
		h.logger.ErrorContext(ctx, "Failed to load provider from database",
			"provider", providerName,
			"error", err)
		return "", "", err
	}

	// Clone the request body for parsing since providers read it
	bodyBytes, err := cloneRequestBody(req)
	if err != nil {
		return "", "", err
	}
	req.Body = bodyBytes

	return provider.ParseDLR(ctx, req)
}

// UnknownProviderError represents an error for unknown providers
type UnknownProviderError struct {
	Name string
}

func (e *UnknownProviderError) Error() string {
	return "unknown provider: " + e.Name
}

// HandleTermiiWebhook is a dedicated handler for Termii webhooks
func (h *WebhookHandler) HandleTermiiWebhook(c *gin.Context) {
	h.handleProviderSpecificWebhook(c, "TERMII")
}

// HandleAfricaTalkingWebhook is a dedicated handler for AfricaTalking webhooks
func (h *WebhookHandler) HandleAfricaTalkingWebhook(c *gin.Context) {
	h.handleProviderSpecificWebhook(c, "AFRICATALKING")
}

// HandleSimpuWebhook is a dedicated handler for Simpu webhooks
func (h *WebhookHandler) HandleSimpuWebhook(c *gin.Context) {
	h.handleProviderSpecificWebhook(c, "SIMPU")
}

// HandleSimpuOTPWebhook is a dedicated handler for Simpu OTP webhooks
func (h *WebhookHandler) HandleSimpuOTPWebhook(c *gin.Context) {
	h.handleProviderSpecificWebhook(c, "SIMPU_OTP")
}

// HandleEBulkSMSWebhook is a dedicated handler for eBulkSMS webhooks
func (h *WebhookHandler) HandleEBulkSMSWebhook(c *gin.Context) {
	h.handleProviderSpecificWebhook(c, "EBULKSMS")
}

// HandleMultiTexterWebhook is a dedicated handler for MultiTexter webhooks
func (h *WebhookHandler) HandleMultiTexterWebhook(c *gin.Context) {
	h.handleProviderSpecificWebhook(c, "MULTITEXTER")
}

// handleProviderSpecificWebhook handles webhooks for a specific provider
func (h *WebhookHandler) handleProviderSpecificWebhook(c *gin.Context, providerName string) {
	h.handleWebhook(c, providerName)
}

// processDLR contains the common DLR processing logic
func (h *WebhookHandler) processDLR(c *gin.Context, rawID int64, messageID, status string) {
	ctx := c.Request.Context()

	// Look up the message segment by MNO message ID
	segment, err := h.dbQueries.FindSegmentByMnoMessageID(ctx, &messageID)
	if err != nil {
		h.logger.ErrorContext(ctx, "Failed to find message segment",
			"mno_message_id", messageID,
			"error", err)
		h.recordWebhookResult(ctx, rawID, webhookOutcome{status: "unmatched", mnoMessageID: messageID, dlrStatus: status, note: err.Error()})
		// Still return 200 to acknowledge receipt
		c.JSON(http.StatusOK, gin.H{"status": "acknowledged", "warning": "message not found"})
		return
	}

	// Use the routed MNO ID from the segment query
	// For HTTP MNO connections, we'll use the first active connection
	// In practice, the connection ID is stored in mno_connection_id field of message_segments
	// but since FindSegmentByMnoMessageID doesn't return it, we need to work with what we have

	// For now, use conn_id from query params if available
	connIDStr := c.Query("conn_id")
	var connID int32
	if connIDStr != "" {
		// Parse the connection ID from query
		var parsed int64
		if _, err := fmt.Sscanf(connIDStr, "%d", &parsed); err == nil {
			connID = int32(parsed)
		}
	}

	// If no conn_id in query and we have a routing assignment, look it up
	if connID == 0 && segment.RoutingAssignmentID != nil {
		assignment, err := h.dbQueries.GetRoutingAssignmentByID(ctx, *segment.RoutingAssignmentID)
		if err == nil {
			// Use the MNO ID to find an active connection
			// This is a simplified approach - in production you might want to store the actual connection ID used
			if segment.RoutedMnoID != nil {
				connID = *segment.RoutedMnoID // Use MNO ID as fallback
			}
			_ = assignment // Silence unused warning
		}
	}

	if connID == 0 {
		h.logger.WarnContext(ctx, "Cannot determine connection ID for DLR",
			"segment_id", segment.SegmentID,
			"mno_message_id", messageID)
		h.recordWebhookResult(ctx, rawID, webhookOutcome{status: "no_connection", mnoMessageID: messageID, dlrStatus: status, segmentID: &segment.SegmentID})
		c.JSON(http.StatusOK, gin.H{"status": "acknowledged", "warning": "no connection ID"})
		return
	}

	// Update the segment DLR status directly in the database
	err = h.dbQueries.UpdateSegmentDLR(ctx, database.UpdateSegmentDLRParams{
		DlrStatus: &status,
		ErrorCode: nil, // TODO: Extract error code from DLR if available
		ID:        segment.SegmentID,
	})
	if err != nil {
		h.logger.ErrorContext(ctx, "Failed to update segment DLR status",
			"segment_id", segment.SegmentID,
			"error", err)
		h.recordWebhookResult(ctx, rawID, webhookOutcome{status: "update_failed", mnoMessageID: messageID, dlrStatus: status, segmentID: &segment.SegmentID, note: err.Error()})
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update DLR status"})
		return
	}

	h.logger.InfoContext(ctx, "DLR webhook processed successfully",
		"mno_message_id", messageID,
		"status", status,
		"segment_id", segment.SegmentID)

	h.recordWebhookResult(ctx, rawID, webhookOutcome{status: "processed", mnoMessageID: messageID, dlrStatus: status, segmentID: &segment.SegmentID})
	c.JSON(http.StatusOK, gin.H{"status": "success"})
}

// cloneRequestBody clones the request body to allow multiple reads
func cloneRequestBody(req *http.Request) (io.ReadCloser, error) {
	if req.Body == nil {
		return nil, nil
	}

	bodyBytes, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	req.Body.Close()

	return io.NopCloser(bytes.NewReader(bodyBytes)), nil
}

// storedWebhookResponse is one stored DLR webhook.
type storedWebhookResponse struct {
	ID               int64           `json:"id"`
	Provider         *string         `json:"provider"`
	MnoConnectionID  *int32          `json:"mno_connection_id"`
	RequestPath      *string         `json:"request_path"`
	RemoteAddr       *string         `json:"remote_addr"`
	Headers          json.RawMessage `json:"headers"`
	RawPayload       *string         `json:"raw_payload"`
	MnoMessageID     *string         `json:"mno_message_id"`
	DlrStatus        *string         `json:"dlr_status"`
	MessageSegmentID *int64          `json:"message_segment_id"`
	ProcessingStatus string          `json:"processing_status"`
	ProcessingNote   *string         `json:"processing_note"`
	ReceivedAt       *time.Time      `json:"received_at"`
	ProcessedAt      *time.Time      `json:"processed_at"`
}

// ListStoredWebhooks handles GET /delivery-reports/received: the stored DLR webhooks, newest first,
// optionally filtered by provider and MNO message ID.
func (h *WebhookHandler) ListStoredWebhooks(c *gin.Context) {
	ctx := c.Request.Context()

	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "50"))
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	offset, _ := strconv.Atoi(c.DefaultQuery("offset", "0"))
	if offset < 0 {
		offset = 0
	}
	params := database.ListDeliveryReportsRawParams{LimitVal: int32(limit), OffsetVal: int32(offset)}
	if v := c.Query("provider"); v != "" {
		params.Provider = &v
	}
	if v := c.Query("mno_message_id"); v != "" {
		params.MnoMessageID = &v
	}

	rows, err := h.dbQueries.ListDeliveryReportsRaw(ctx, params)
	if err != nil {
		h.logger.ErrorContext(ctx, "Failed to list stored webhooks", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list stored webhooks"})
		return
	}

	out := make([]storedWebhookResponse, 0, len(rows))
	for _, r := range rows {
		item := storedWebhookResponse{
			ID: r.ID, Provider: r.Provider, MnoConnectionID: r.MnoConnectionID, RequestPath: r.RequestPath,
			RemoteAddr: r.RemoteAddr, RawPayload: r.RawPayload, MnoMessageID: r.MnoMessageID, DlrStatus: r.DlrStatus,
			MessageSegmentID: r.MessageSegmentID, ProcessingStatus: r.ProcessingStatus, ProcessingNote: r.ProcessingNote,
		}
		if len(r.Headers) > 0 {
			item.Headers = json.RawMessage(r.Headers)
		}
		if r.ReceivedAt.Valid {
			t := r.ReceivedAt.Time
			item.ReceivedAt = &t
		}
		if r.ProcessedAt.Valid {
			t := r.ProcessedAt.Time
			item.ProcessedAt = &t
		}
		out = append(out, item)
	}
	c.JSON(http.StatusOK, gin.H{"data": out, "limit": limit, "offset": offset})
}
