package errs

import "errors"

var (
    ErrNotFound       = errors.New("not found")
    ErrUnauthorized   = errors.New("unauthorized")
    ErrInvalidPayload = errors.New("invalid payload")
    ErrProviderFailed = errors.New("provider failed")
    ErrRateLimited    = errors.New("rate limited")
    ErrConflict       = errors.New("conflict")
)
