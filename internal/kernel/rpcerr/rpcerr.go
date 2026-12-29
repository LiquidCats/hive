// Package rpcerr carries the {code, message} API errors in gRPC statuses.
package rpcerr

import (
	"github.com/rotisserie/eris"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/LiquidCats/libraries/logger"
)

const domain = "hive"

// ErrBadRequest is a request the adapter could not read.
var ErrBadRequest = New(codes.InvalidArgument, "bad_request", "Malformed request")

// Rule says how clients see a domain error.
type Rule struct {
	Err     error
	Code    codes.Code
	Reason  string
	Message string
	// Log writes the wrapped details to the log; clients only get Message.
	Log bool
}

// New returns a status whose reason and message reach the API client.
// Return it as is: wrapping would add the wrap text to the message.
func New(code codes.Code, reason, message string) error {
	//nolint:exhaustruct // no metadata
	st, err := status.New(code, message).
		WithDetails(&errdetails.ErrorInfo{
			Reason: reason,
			Domain: domain,
		})
	if err != nil {
		return status.Error(code, message)
	}

	return st.Err()
}

// Map returns the status of the first rule that matches err. Other errors are logged and become an internal error
// without details, except statuses made by [New], which pass through.
func Map(l logger.Logger, rules []Rule, err error) error {
	for _, rule := range rules {
		if !eris.Is(err, rule.Err) {
			continue
		}

		if rule.Log {
			l.Warn(rule.Reason, logger.Err(err))
		}

		return New(rule.Code, rule.Reason, rule.Message)
	}

	if Reason(err) != "" {
		return err
	}

	l.Error("request failed", logger.Err(err))

	return New(codes.Internal, "internal_error", "Something went wrong")
}

// Reason returns the reason [New] stored, or "" for other errors.
func Reason(err error) string {
	st, ok := status.FromError(err)
	if !ok {
		return ""
	}

	for _, detail := range st.Details() {
		if info, isInfo := detail.(*errdetails.ErrorInfo); isInfo && info.GetDomain() == domain {
			return info.GetReason()
		}
	}

	return ""
}
