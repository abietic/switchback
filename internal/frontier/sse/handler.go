// Package frontiersse streams durable projection deltas and control events.
package frontiersse

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	projectionapp "github.com/abietic/switchback/internal/eventingprojection/application"
)

type Options struct {
	Viewer       projectionapp.Viewer
	Views        *projectionapp.ViewContinuityReader
	Transient    *projectionapp.TransientBroker
	PollInterval time.Duration
	Heartbeat    time.Duration
}

type Handler struct {
	viewer       projectionapp.Viewer
	views        *projectionapp.ViewContinuityReader
	transient    *projectionapp.TransientBroker
	pollInterval time.Duration
	heartbeat    time.Duration
}

func NewHandler(options Options) (*Handler, error) {
	if options.Viewer.TenantID == "" || options.Viewer.UserID == "" || options.Views == nil {
		return nil, fmt.Errorf("Frontier SSE viewer and continuity reader are required")
	}
	poll := options.PollInterval
	if poll == 0 {
		poll = 250 * time.Millisecond
	}
	heartbeat := options.Heartbeat
	if heartbeat == 0 {
		heartbeat = 15 * time.Second
	}
	if poll <= 0 || heartbeat <= 0 {
		return nil, fmt.Errorf("Frontier SSE intervals are invalid")
	}
	return &Handler{
		viewer: options.Viewer, views: options.Views, transient: options.Transient,
		pollInterval: poll, heartbeat: heartbeat,
	}, nil
}

func (handler *Handler) ServeHTTP(response http.ResponseWriter, request *http.Request) {
	epoch, cursor, err := requestedCursor(request)
	if err != nil {
		http.Error(response, "invalid replay cursor", http.StatusBadRequest)
		return
	}
	resumeQuery := projectionapp.ResumeQuery{
		Viewer: handler.viewer, ViewType: request.PathValue("view_type"), ViewID: request.PathValue("view_id"),
		AfterEpoch: epoch, AfterCursor: cursor,
	}
	batch, err := handler.views.Resume(request.Context(), resumeQuery)
	if err != nil {
		if errors.Is(err, projectionapp.ErrViewUnavailable) || errors.Is(err, projectionapp.ErrInvalidViewQuery) {
			http.Error(response, "view unavailable", http.StatusNotFound)
			return
		}
		http.Error(response, "projection unavailable", http.StatusServiceUnavailable)
		return
	}
	if _, ok := response.(http.Flusher); !ok {
		http.Error(response, "stream unsupported", http.StatusInternalServerError)
		return
	}
	response.Header().Set("Content-Type", "text/event-stream")
	response.Header().Set("Cache-Control", "no-cache, no-transform")
	response.Header().Set("X-Accel-Buffering", "no")
	response.WriteHeader(http.StatusOK)
	once := request.URL.Query().Get("once") == "1"
	var transient <-chan projectionapp.TransientDisplayDelta
	var cancelTransient func()
	if !once && batch.Control == nil && handler.transient != nil && resumeQuery.ViewType == projectionapp.ViewWorkerDetail {
		transient, cancelTransient, err = handler.transient.Subscribe(resumeQuery.ViewID)
		if err != nil {
			return
		}
		defer cancelTransient()
	}
	stream := http.NewResponseController(response)
	// A failed write or flush must end this stream. Resume from the client's
	// cursor on reconnect, never from a batch the client may not have seen.
	send := func(batch projectionapp.ResumeResult) bool {
		if writeBatch(response, batch) != nil || stream.Flush() != nil || batch.Control != nil {
			return false
		}
		if len(batch.Deltas) > 0 {
			last := batch.Deltas[len(batch.Deltas)-1]
			resumeQuery.AfterEpoch, resumeQuery.AfterCursor = last.ViewEpoch, last.ViewCursor
		}
		return true
	}
	if !send(batch) || once {
		return
	}
	poll := time.NewTicker(handler.pollInterval)
	heartbeat := time.NewTicker(handler.heartbeat)
	defer poll.Stop()
	defer heartbeat.Stop()
	for {
		select {
		case <-request.Context().Done():
			return
		case delta, ok := <-transient:
			if !ok {
				transient = nil
				continue
			}
			if WriteTransient(response, delta) != nil || stream.Flush() != nil {
				return
			}
		case <-heartbeat.C:
			if writeHeartbeat(response, resumeQuery) != nil || stream.Flush() != nil {
				return
			}
		case <-poll.C:
			batch, err := handler.views.Resume(request.Context(), resumeQuery)
			if err != nil {
				return
			}
			if (batch.Control != nil || len(batch.Deltas) > 0) && !send(batch) {
				return
			}
		}
	}
}

func requestedCursor(request *http.Request) (uint64, uint64, error) {
	value := request.Header.Get("Last-Event-ID")
	if value == "" {
		value = request.URL.Query().Get("cursor")
	}
	parts := strings.Split(value, ":")
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("cursor must contain epoch and sequence")
	}
	epoch, err := strconv.ParseUint(parts[0], 10, 64)
	if err != nil || epoch == 0 {
		return 0, 0, fmt.Errorf("cursor epoch is invalid")
	}
	cursor, err := strconv.ParseUint(parts[1], 10, 64)
	if err != nil {
		return 0, 0, fmt.Errorf("cursor sequence is invalid")
	}
	return epoch, cursor, nil
}

// Keep the comment for existing consumers. EventSource can only observe the
// named event. Report this connection's flushed position, never the store head
// (which can be ahead of the replay batch). The hint has no SSE id.
func writeHeartbeat(w io.Writer, q projectionapp.ResumeQuery) error {
	if err := writeFrame(w, []byte(": heartbeat\n\n")); err != nil {
		return err
	}
	return writeSSE(w, "", "projection_heartbeat", struct {
		SchemaVersion string `json:"schema_version"`
		ViewType      string `json:"view_type"`
		ViewID        string `json:"view_id"`
		ViewEpoch     uint64 `json:"view_epoch"`
		ViewCursor    uint64 `json:"view_cursor"`
	}{
		SchemaVersion: "frontier.projection_heartbeat.v1",
		ViewType:      q.ViewType, ViewID: q.ViewID,
		ViewEpoch: q.AfterEpoch, ViewCursor: q.AfterCursor,
	})
}

func writeBatch(response io.Writer, batch projectionapp.ResumeResult) error {
	if batch.Control != nil {
		return writeSSE(response, "", batch.Control.EventType, batch.Control)
	}
	for _, delta := range batch.Deltas {
		id := fmt.Sprintf("%d:%d", delta.ViewEpoch, delta.ViewCursor)
		if err := writeSSE(response, id, "projection_delta", delta); err != nil {
			return err
		}
	}
	return nil
}

func writeSSE(response io.Writer, id, event string, value any) error {
	encoded, err := json.Marshal(value)
	if err != nil {
		return err
	}
	var frame []byte
	if id != "" {
		frame = fmt.Appendf(frame, "id: %s\n", id)
	}
	frame = fmt.Appendf(frame, "event: %s\ndata: %s\n\n", event, encoded)
	return writeFrame(response, frame)
}

func writeFrame(response io.Writer, frame []byte) error {
	n, err := response.Write(frame)
	if err == nil && n != len(frame) {
		return io.ErrShortWrite
	}
	return err
}

// WriteTransient emits a best-effort display event without an SSE id. It can
// never advance a durable View cursor.
func WriteTransient(writer io.Writer, delta projectionapp.TransientDisplayDelta) error {
	if writer == nil {
		return fmt.Errorf("transient SSE writer is required")
	}
	if err := projectionapp.ValidateTransientDelta(delta); err != nil {
		return err
	}
	encoded, err := json.Marshal(delta)
	if err != nil {
		return fmt.Errorf("encode transient display event: %w", err)
	}
	_, err = fmt.Fprintf(writer, "event: transient_display_delta\ndata: %s\n\n", encoded)
	return err
}
