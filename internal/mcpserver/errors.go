package mcpserver

import (
	"context"
	"errors"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/tripsyapp/cli/v2/internal/api"
)

// clientError is reserved for messages written for MCP clients.
type clientError string

const (
	errIDRequired     clientError = "id is required"
	errTripIDRequired clientError = "trip_id is required"
	errDataRequired   clientError = "data is required"
)

func (e clientError) Error() string { return string(e) }

// The SDK includes tool errors in the result text. Only forward known public
// messages. Other errors can contain response bodies, URLs or credentials.
func publicToolError(err error) error {
	if errors.Is(err, api.ErrIncompleteList) {
		return api.ErrIncompleteList
	}
	switch e := err.(type) {
	case clientError:
		return e
	case api.TransportationTypeError:
		if e == api.ErrTransportationTypeNotString {
			return api.ErrTransportationTypeNotString
		}
		return errors.New(api.TransportationTypeGuidance)
	}
	// Return only the fixed guidance, never a wrapper or its context.
	for _, safe := range []error{api.ErrSubscriptionUpdate, api.ErrResponseSizeLimit, api.ErrPageLimit} {
		if errors.Is(err, safe) {
			return safe
		}
	}
	// Keep an explicit HTTP status even if the error also wraps a deadline.
	var status *api.Error
	if errors.As(err, &status) && status != nil {
		return fmt.Errorf("Tripsy API returned HTTP %d", status.StatusCode)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return errors.New("Tripsy request timed out. If you requested a change, check whether it was applied before retrying.")
	}
	return errors.New("Tripsy request failed")
}

// The SDK can fail after a handler returns, for example while encoding its
// output. It sends uncoded errors as internal errors with their original text.
func sanitizeInternalErrors(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		result, err := next(ctx, method, req)
		if err == nil {
			return result, nil
		}
		var rpcErr *jsonrpc.Error
		if errors.As(err, &rpcErr) && rpcErr.Code != jsonrpc.CodeInternalError {
			return nil, rpcErr
		}
		return nil, &jsonrpc.Error{Code: jsonrpc.CodeInternalError, Message: "Internal server error"}
	}
}
