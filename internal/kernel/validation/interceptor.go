// Package validation enforces the protovalidate rules of the .proto files.
package validation

import (
	"context"

	"buf.build/go/protovalidate"
	"github.com/LiquidCats/libraries/logger"
	"github.com/rotisserie/eris"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/proto"

	"github.com/LiquidCats/hive/internal/kernel/rpcerr"
)

// Interceptor refuses requests that break the rules in their .proto file. Put it after the identity interceptor,
// so that only callers with access learn what is wrong.
func Interceptor(l logger.Logger) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		msg, ok := req.(proto.Message)
		if !ok {
			return nil, rpcerr.Map(l, nil, eris.Errorf("request %T is not a protobuf message", req))
		}

		// Clients get one code and one message, so the first violation is enough.
		if err := protovalidate.Validate(msg, protovalidate.WithFailFast()); err != nil {
			return nil, fail(l, err)
		}

		return next(ctx, req)
	}
}

// fail never includes the refused value: it can be a password or a key.
func fail(l logger.Logger, err error) error {
	var invalid *protovalidate.ValidationError
	if !eris.As(err, &invalid) || len(invalid.Violations) == 0 {
		return rpcerr.Map(l, nil, eris.Wrap(err, "validate request")) // the rule itself is broken
	}

	violation := invalid.Violations[0].Proto

	// A cel rule carries the API error code and a message for the user; built-in rules have neither.
	if rule := violation.GetRule().GetElements(); len(rule) > 0 && rule[0].GetFieldName() == "cel" {
		return rpcerr.New(codes.InvalidArgument, violation.GetRuleId(), violation.GetMessage())
	}

	return rpcerr.New(codes.InvalidArgument, "bad_request",
		protovalidate.FieldPathString(violation.GetField())+": "+violation.GetMessage())
}
