package catalog

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"

	"github.com/amir1226/mini-ecommerce/catalog/pb"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/reflection"
	"google.golang.org/grpc/status"
)

type grpcServer struct {
	service Service
	pb.UnimplementedCatalogServiceServer
}

func ListenGRPC(s Service, port int) error {
	lis, err := net.Listen("tcp", fmt.Sprintf(":%d", port))
	if err != nil {
		return err
	}
	server := grpc.NewServer()
	pb.RegisterCatalogServiceServer(server, &grpcServer{
		UnimplementedCatalogServiceServer: pb.UnimplementedCatalogServiceServer{},
		service:                           s,
	})
	reflection.Register(server)
	return server.Serve(lis)
}

func (s *grpcServer) PostProduct(ctx context.Context, req *pb.PostProductRequest) (*pb.PostProductResponse, error) {
	p, err := s.service.PostProduct(ctx, req.GetName(), req.GetDescription(), req.GetPrice())
	if err != nil {
		return nil, toStatus("Error posting product", err)
	}
	return &pb.PostProductResponse{Product: toProtoProduct(*p)}, nil
}

func (s *grpcServer) GetProduct(ctx context.Context, req *pb.GetProductRequest) (*pb.GetProductResponse, error) {
	p, err := s.service.GetProduct(ctx, req.GetId())
	if err != nil {
		return nil, toStatus("Error getting product", err)
	}
	return &pb.GetProductResponse{Product: toProtoProduct(*p)}, nil
}

func (s *grpcServer) GetProducts(ctx context.Context, req *pb.GetProductsRequest) (*pb.GetProductsResponse, error) {
	var res []Product
	var total uint64
	var err error
	if req.Query != "" {
		res, total, err = s.service.SearchProducts(ctx, req.Query, req.Skip, req.Take)
	} else if len(req.Ids) > 0 {
		res, err = s.service.GetProductsWithIDs(ctx, req.Ids)
		total = uint64(len(res))
	} else {
		res, total, err = s.service.GetProducts(ctx, req.Skip, req.Take)
	}

	if err != nil {
		return nil, toStatus("Error getting products", err)
	}

	products := make([]*pb.GetProductResponse, 0, len(res))
	for _, p := range res {
		products = append(products, &pb.GetProductResponse{Product: toProtoProduct(p)})
	}
	return &pb.GetProductsResponse{
		Products: products,
		Total:    int32(total),
	}, nil
}

func toProtoProduct(p Product) *pb.Product {
	return &pb.Product{
		Id:          p.ID,
		Name:        p.Name,
		Description: p.Description,
		Price:       p.Price,
	}
}

// toStatus maps domain errors to gRPC status codes
func toStatus(msg string, err error) error {
	switch {
	case errors.Is(err, ErrNotFound):
		return status.Error(codes.NotFound, err.Error())
	case errors.Is(err, ErrInvalidName), errors.Is(err, ErrInvalidPrice), errors.Is(err, ErrPaginationTooDeep):
		return status.Error(codes.InvalidArgument, err.Error())
	default:
		log.Printf("%s: %v", msg, err)
		return status.Error(codes.Internal, "internal error")
	}
}
