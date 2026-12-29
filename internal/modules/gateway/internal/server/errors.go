package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/LiquidCats/libraries/logger"
	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/LiquidCats/hive/internal/kernel/rpcerr"
)

type errorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type errorWriter struct {
	log logger.Logger
}

func (e errorWriter) handleError(
	_ context.Context, _ *runtime.ServeMux, _ runtime.Marshaler, w http.ResponseWriter, r *http.Request, err error,
) {
	e.write(w, r, err)
}

// handleRoutingError answers requests that match no route, for example "not_found" for 404.
func (e errorWriter) handleRoutingError(
	_ context.Context, _ *runtime.ServeMux, _ runtime.Marshaler, w http.ResponseWriter, _ *http.Request, httpStatus int,
) {
	text := http.StatusText(httpStatus)
	e.writeBody(w, httpStatus, errorBody{Code: strings.ReplaceAll(strings.ToLower(text), " ", "_"), Message: text})
}

// write sends the reason and message a service chose. The message of any other error stays in the log:
// it can name internal hosts.
func (e errorWriter) write(w http.ResponseWriter, r *http.Request, err error) {
	st := status.Convert(err)

	if reason := rpcerr.Reason(err); reason != "" {
		e.writeBody(w, runtime.HTTPStatusFromCode(st.Code()), errorBody{Code: reason, Message: st.Message()})

		return
	}

	if st.Code() == codes.InvalidArgument { // the gateway could not decode the request
		e.writeBody(w, http.StatusBadRequest, errorBody{Code: "bad_request", Message: "Malformed request"})

		return
	}

	e.log.Error("request failed", logger.Str("path", r.URL.Path), logger.Err(err))

	if st.Code() == codes.Unavailable || st.Code() == codes.DeadlineExceeded {
		e.writeBody(w, http.StatusServiceUnavailable,
			errorBody{Code: "unavailable", Message: "Service is not available, try again"})

		return
	}

	e.writeBody(w, http.StatusInternalServerError, errorBody{Code: "internal_error", Message: "Something went wrong"})
}

func (e errorWriter) writeBody(w http.ResponseWriter, httpStatus int, body errorBody) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(httpStatus)

	if err := json.NewEncoder(w).Encode(body); err != nil {
		e.log.Warn("write error response", logger.Err(err))
	}
}
