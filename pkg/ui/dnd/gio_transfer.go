package dnd

import (
	"fmt"
	"io"
	"strings"

	gioapp "github.com/NullPunktsystems/santokki/app"
	gioevent "github.com/NullPunktsystems/santokki/io/event"
	"github.com/NullPunktsystems/santokki/io/transfer"
	"github.com/NullPunktsystems/santokki/layout"
)

// MaxDropEventPayloadBytes bounds OS drag-and-drop URI-list transfer payloads.
const MaxDropEventPayloadBytes = 64 << 10 // 64 KiB

// AcceptedDropMIMETypes lists the MIME types recognized as OS file-drop payloads.
var AcceptedDropMIMETypes = []string{
	"text/uri-list",
	"text/plain",
	"public.file-url",
	"application/x-gio-file-drop",
}

// IsAcceptedDropMIME reports whether mime is a supported file-drop transfer MIME type.
func IsAcceptedDropMIME(mime string) bool {
	norm := strings.ToLower(strings.TrimSpace(mime))
	if norm == "" {
		return true
	}
	if idx := strings.IndexByte(norm, ';'); idx >= 0 {
		norm = strings.TrimSpace(norm[:idx])
	}
	for _, m := range AcceptedDropMIMETypes {
		if norm == m {
			return true
		}
	}
	return false
}

// DispatchOSWindowEvent inspects a Gio window/app/transfer event and routes
// OS file-drop payloads into Router.EnqueueFileDrop without blocking the UI thread.
func DispatchOSWindowEvent(router *Router, ev gioevent.Event) bool {
	if router == nil || ev == nil {
		return false
	}
	switch e := ev.(type) {
	case gioapp.URLEvent:
		if e.URL == nil {
			return false
		}
		_ = router.EnqueueFileDrop(e.URL.String())
		return true
	case *gioapp.URLEvent:
		if e == nil || e.URL == nil {
			return false
		}
		_ = router.EnqueueFileDrop(e.URL.String())
		return true
	case transfer.DataEvent:
		return dispatchTransferDataEvent(router, e)
	case *transfer.DataEvent:
		if e == nil {
			return false
		}
		return dispatchTransferDataEvent(router, *e)
	default:
		return false
	}
}

func dispatchTransferDataEvent(router *Router, e transfer.DataEvent) bool {
	if !IsAcceptedDropMIME(e.Type) || e.Open == nil {
		return false
	}
	rc := e.Open()
	if rc == nil {
		return false
	}
	raw, err := io.ReadAll(io.LimitReader(rc, MaxDropEventPayloadBytes+1))
	_ = rc.Close()
	if err != nil {
		router.recordFailure("", "", fmt.Errorf("dnd: read transfer payload: %w", err))
		return true
	}
	if len(raw) > MaxDropEventPayloadBytes {
		router.recordFailure("", "", fmt.Errorf("dnd: transfer payload exceeds %d byte cap", MaxDropEventPayloadBytes))
		return true
	}
	_ = router.EnqueueFileDrop(string(raw))
	return true
}

// PumpGioTransferFileDrops registers Gio transfer.TargetFilter MIME handlers on tag
// and routes any delivered OS drag-and-drop DataEvents into Router.EnqueueFileDrop.
func PumpGioTransferFileDrops(gtx layout.Context, tag gioevent.Tag, router *Router) int {
	if router == nil || tag == nil {
		return 0
	}
	filters := make([]gioevent.Filter, len(AcceptedDropMIMETypes))
	for i, mime := range AcceptedDropMIMETypes {
		filters[i] = transfer.TargetFilter{Target: tag, Type: mime}
	}
	handled := 0
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			break
		}
		if DispatchOSWindowEvent(router, ev) {
			handled++
		}
	}
	return handled
}
