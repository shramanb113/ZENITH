package server

import (
	"context"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestAPanickingCallIsAnInternalError(t *testing.T) {
	_, err := RecoverUnary()(context.Background(), nil, &grpc.UnaryServerInfo{FullMethod: "/x/Y"},
		func(context.Context, any) (any, error) { panic("handler") })
	if status.Code(err) != codes.Internal {
		t.Errorf("unary: %v", err)
	}
	err = RecoverStream()(nil, nil, &grpc.StreamServerInfo{FullMethod: "/x/Y"},
		func(any, grpc.ServerStream) error { panic("handler") })
	if status.Code(err) != codes.Internal {
		t.Errorf("stream: %v", err)
	}
}
