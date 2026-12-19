package extapi

import (
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/Resinat/Resin/internal/api"
)

// ReadBody reads the request body, applying an optional per-handler maxBytes cap
// (when maxBytes > 0) alongside any outer middleware limit. On failure it writes
// the standard 400 INVALID_ARGUMENT or 413 PAYLOAD_TOO_LARGE error response and
// returns ok=false.
func ReadBody(w http.ResponseWriter, r *http.Request, maxBytes int64) ([]byte, bool) {
	if r.Body == nil {
		api.WriteError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "request body is required")
		return nil, false
	}
	reader := r.Body
	if maxBytes > 0 {
		reader = http.MaxBytesReader(w, reader, maxBytes)
	}
	body, err := io.ReadAll(reader)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			api.WriteError(w, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE",
				fmt.Sprintf("request body too large (max %d bytes)", maxErr.Limit))
			return nil, false
		}
		api.WriteError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "failed to read body")
		return nil, false
	}
	return body, true
}
