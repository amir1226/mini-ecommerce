package account

import (
	"context"
	"fmt"
	"net"

	"github.com/amir1226/mini-ecommerce/account/pb"
	"google.golang.org/grpc"
	"google.golang.org/grpc/reflection"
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
		return nil, err
	}
	return &pb.PostAccountResponse{Account: &pb.Account{Id: acc.ID, Name: acc.Name}}, nil
}

func (s *grpcServer) GetAccount(ctx context.Context, r *pb.GetAccountRequest) (*pb.GetAccountResponse, error) {
	acc, err := s.service.GetAccountByID(ctx, r.Id)
	if err != nil {
		return nil, err
	}
	if acc == nil {
		return &pb.GetAccountResponse{Account: nil}, nil
	}
	return &pb.GetAccountResponse{Account: &pb.Account{Id: acc.ID, Name: acc.Name}}, nil
}

func (s *grpcServer) ListAccounts(ctx context.Context, r *pb.GetAccountsRequest) (*pb.GetAccountsResponse, error) {
	accounts, err := s.service.ListAccounts(ctx, uint64(r.Skip), uint64(r.Take))
	if err != nil {
		return nil, err
	}
	pbAccounts := make([]*pb.GetAccountResponse, len(accounts))
	for i, acc := range accounts {
		pbAccounts[i] = &pb.GetAccountResponse{Account: &pb.Account{Id: acc.ID, Name: acc.Name}}
	}
	total := len(accounts)
	return &pb.GetAccountsResponse{Accounts: pbAccounts, Total: int32(total)}, nil
}
