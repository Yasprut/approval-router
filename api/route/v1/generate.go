package routev1

// Run with protoc 3.21.12 and protoc-gen-go v1.36.11 (versions used for this file).
// This generates message and service types. The handwritten handler must
// validate requests and responses explicitly.
//go:generate protoc -I../../.. --go_out=../../.. --go_opt=paths=source_relative --go-grpc_out=../../.. --go-grpc_opt=paths=source_relative api/route/v1/route.proto
