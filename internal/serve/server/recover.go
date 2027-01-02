package server

import (
	"context"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/shramanb113/ZENITH/internal/panics"
)

// gRPC does not recover a panic in a handler: without these one request ends
// the server.

// RecoverUnary answers a panicking call with codes.Internal.
func RecoverUnary() grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (resp any, err error) {
		defer panics.Recover("grpc "+info.FullMethod, func(error) {
			resp, err = nil, status.Error(codes.Internal, "internal error")
		})
		return handler(ctx, req)
	}
}

// RecoverStream is RecoverUnary for streams.
func RecoverStream() grpc.StreamServerInterceptor {
	return func(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) (err error) {
		defer panics.Recover("grpc "+info.FullMethod, func(error) {
			err = status.Error(codes.Internal, "internal error")
		})
		return handler(srv, ss)
	}
}
