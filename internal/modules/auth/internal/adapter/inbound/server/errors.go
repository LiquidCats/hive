package server

import (
	"github.com/LiquidCats/libraries/logger"
	"google.golang.org/grpc/codes"

	"github.com/LiquidCats/hive/internal/kernel/rpcerr"
	"github.com/LiquidCats/hive/internal/kernel/values"
	domainerrors "github.com/LiquidCats/hive/internal/modules/auth/internal/core/domain/errors"
)

//nolint:exhaustruct // Log is set only where the details matter
var rules = []rpcerr.Rule{
	{Err: domainerrors.ErrInvalidUsername, Code: codes.InvalidArgument, Reason: "invalid_username",
		Message: "Username must be 3 to 64 letters, digits, '.', '_' or '-', starting with a letter or digit"},
	{Err: domainerrors.ErrCeremonyNotFound, Code: codes.FailedPrecondition, Reason: "ceremony_not_found",
		Message: "Passkey request expired, try again"},
	{Err: values.ErrInvalidRole, Code: codes.InvalidArgument, Reason: "invalid_role",
		Message: "Role must be admin or user"},
	{Err: domainerrors.ErrCannotManageSelf, Code: codes.FailedPrecondition, Reason: "cannot_manage_self",
		Message: "You cannot change your own account"},
	{Err: domainerrors.ErrUsernameTaken, Code: codes.AlreadyExists, Reason: "username_taken",
		Message: "Username is already taken"},
	{Err: domainerrors.ErrUserDisabled, Code: codes.Aborted, Reason: "user_disabled",
		Message: "Approve or enable the user first"},
	{Err: domainerrors.ErrUserNotFound, Code: codes.NotFound, Reason: "user_not_found", Message: "User not found"},
	{Err: domainerrors.ErrUnauthenticated, Code: codes.Unauthenticated, Reason: "unauthenticated",
		Message: "Sign in required"},
	{Err: domainerrors.ErrApprovalPending, Code: codes.PermissionDenied, Reason: "approval_pending",
		Message: "Account is awaiting approval or disabled"},
	// Details stay in logs: go-webauthn messages describe what the server checked.
	{Err: domainerrors.ErrVerification, Code: codes.Unauthenticated, Reason: "verification_failed",
		Message: "Passkey not recognized", Log: true},
}

func fail(l logger.Logger, err error) error {
	return rpcerr.Map(l, rules, err)
}
