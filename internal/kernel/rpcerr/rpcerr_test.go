package rpcerr_test

import (
	"bytes"
	"testing"

	"github.com/LiquidCats/libraries/logger"
	"github.com/rotisserie/eris"
	"github.com/stretchr/testify/assert"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/LiquidCats/hive/internal/kernel/rpcerr"
)

func TestMap(t *testing.T) {
	t.Parallel()

	errQuiet, errLogged := eris.New("quiet"), eris.New("logged")
	rules := []rpcerr.Rule{
		{Err: errQuiet, Code: codes.NotFound, Reason: "quiet", Message: "Not here"},
		{Err: errLogged, Code: codes.FailedPrecondition, Reason: "logged", Message: "Failed", Log: true},
	}

	tests := []struct {
		name       string
		err        error
		wantCode   codes.Code
		wantReason string
		wantMsg    string
		wantLog    bool
	}{
		{name: "wrapped domain error", err: eris.Wrap(errQuiet, "10.0.0.7"), wantCode: codes.NotFound,
			wantReason: "quiet", wantMsg: "Not here"},
		{name: "logged domain error", err: eris.Wrap(errLogged, "10.0.0.7"), wantCode: codes.FailedPrecondition,
			wantReason: "logged", wantMsg: "Failed", wantLog: true},
		{name: "unknown error", err: eris.New("10.0.0.7"), wantCode: codes.Internal,
			wantReason: "internal_error", wantMsg: "Something went wrong", wantLog: true},
		{name: "status with a reason", err: rpcerr.ErrBadRequest, wantCode: codes.InvalidArgument,
			wantReason: "bad_request", wantMsg: "Malformed request"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var log bytes.Buffer

			err := rpcerr.Map(logger.NewSlogAdapter(&log), rules, tt.err)

			st := status.Convert(err)
			assert.Equal(t, tt.wantCode, st.Code())
			assert.Equal(t, tt.wantReason, rpcerr.Reason(err))
			assert.Equal(t, tt.wantMsg, st.Message(), "details never reach the client")
			assert.Equal(t, tt.wantLog, bytes.Contains(log.Bytes(), []byte("10.0.0.7")))
		})
	}
}

func TestReason_ForeignError(t *testing.T) {
	t.Parallel()

	assert.Empty(t, rpcerr.Reason(nil))
	assert.Empty(t, rpcerr.Reason(eris.New("boom")))
	assert.Empty(t, rpcerr.Reason(status.Error(codes.NotFound, "no reason")))
}
