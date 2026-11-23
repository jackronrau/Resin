package pinportapi

import (
	"errors"
	"net/http"

	"github.com/Resinat/Resin/internal/api"
	"github.com/Resinat/Resin/internal/ext/pinport"
)

func writeInvalidArgument(w http.ResponseWriter, message string) {
	api.WriteError(w, http.StatusBadRequest, "INVALID_ARGUMENT", message)
}

func writeServiceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, pinport.ErrInvalidArgument):
		writeInvalidArgument(w, err.Error())
	case errors.Is(err, pinport.ErrNotFound):
		api.WriteError(w, http.StatusNotFound, "NOT_FOUND", err.Error())
	case errors.Is(err, pinport.ErrIPOccupied),
		errors.Is(err, pinport.ErrPortInUse),
		errors.Is(err, pinport.ErrPortUnavailable),
		errors.Is(err, pinport.ErrPortRangeExhausted):
		api.WriteError(w, http.StatusConflict, "CONFLICT", err.Error())
	default:
		api.WriteError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
	}
}
