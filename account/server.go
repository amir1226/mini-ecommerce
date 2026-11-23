package account

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"

	"github.com/amir1226/mini-ecommerce/account/pb"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/reflection"
	"google.golang.org/grpc/status"
)

type grpcServer struct {
	pb.UnimplementedAccountServiceServer
	service Service
}

func ListenGRPC(s Service, port int) error {
	lis, err := net.Listen("tcp", fmt.Sprintf(":%d", port))
	if err != nil {
		return err
	}
	server := grpc.NewServer()
	pb.RegisterAccountServiceServer(server, &grpcServer{
		UnimplementedAccountServiceServer: pb.UnimplementedAccountServiceServer{},
		service:                           s,
	})
	reflection.Register(server)
	return server.Serve(lis)
}

func (s *grpcServer) PostAccount(ctx context.Context, r *pb.PostAccountRequest) (*pb.PostAccountResponse, error) {
	acc, err := s.service.PostAccount(ctx, r.Name)
	if err != nil {
		return nil, toStatus("Error posting account", err)
	}
	return &pb.PostAccountResponse{Account: &pb.Account{Id: acc.ID, Name: acc.Name}}, nil
}

func (s *grpcServer) GetAccount(ctx context.Context, r *pb.GetAccountRequest) (*pb.GetAccountResponse, error) {
	acc, err := s.service.GetAccountByID(ctx, r.Id)
	if err != nil {
		return nil, toStatus("Error getting account", err)
	}
	return &pb.GetAccountResponse{Account: &pb.Account{Id: acc.ID, Name: acc.Name}}, nil
}

func (s *grpcServer) GetAccounts(ctx context.Context, r *pb.GetAccountsRequest) (*pb.GetAccountsResponse, error) {
	accounts, total, err := s.service.ListAccounts(ctx, uint64(r.Skip), uint64(r.Take))
	if err != nil {
		return nil, toStatus("Error listing accounts", err)
	}
	pbAccounts := make([]*pb.GetAccountResponse, len(accounts))
	for i, acc := range accounts {
		pbAccounts[i] = &pb.GetAccountResponse{Account: &pb.Account{Id: acc.ID, Name: acc.Name}}
	}
	return &pb.GetAccountsResponse{Accounts: pbAccounts, Total: int32(total)}, nil
}

// toStatus maps domain errors to gRPC status codes
func toStatus(msg string, err error) error {
	switch {
	case errors.Is(err, ErrNotFound):
		return status.Error(codes.NotFound, err.Error())
	case errors.Is(err, ErrInvalidName):
		return status.Error(codes.InvalidArgument, err.Error())
	default:
		log.Printf("%s: %v", msg, err)
		return status.Error(codes.Internal, "internal error")
	}
}
