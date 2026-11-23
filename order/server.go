package order

import (
	"context"
	"fmt"
	"log"
	"net"

	"github.com/amir1226/mini-ecommerce/account"
	"github.com/amir1226/mini-ecommerce/catalog"
	"github.com/amir1226/mini-ecommerce/order/pb"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/reflection"
	"google.golang.org/grpc/status"
)

type grpcServer struct {
	pb.UnimplementedOrderServiceServer
	service       Service
	accountClient *account.Client
	catalogClient *catalog.Client
}

func ListenGRPC(s Service, accountURL, catalogURL string, port int) error {
	accountClient, err := account.NewClient(accountURL)
	if err != nil {
		return err
	}
	defer accountClient.Close()

	catalogClient, err := catalog.NewClient(catalogURL)
	if err != nil {
		return err
	}
	defer catalogClient.Close()

	lis, err := net.Listen("tcp", fmt.Sprintf(":%d", port))
	if err != nil {
		return err
	}
	server := grpc.NewServer()
	pb.RegisterOrderServiceServer(server, &grpcServer{
		UnimplementedOrderServiceServer: pb.UnimplementedOrderServiceServer{},
		service:                         s,
		accountClient:                   accountClient,
		catalogClient:                   catalogClient,
	})
	reflection.Register(server)
	return server.Serve(lis)
}

func (s *grpcServer) PostOrder(ctx context.Context, r *pb.PostOrderRequest) (*pb.PostOrderResponse, error) {
	if len(r.Products) == 0 {
		return nil, status.Error(codes.InvalidArgument, "order must contain at least one product")
	}

	// Verify the account exists
	if _, err := s.accountClient.GetAccount(ctx, r.AccountId); err != nil {
		if status.Code(err) == codes.NotFound {
			return nil, status.Error(codes.NotFound, "account not found")
		}
		log.Printf("Error getting account: %v", err)
		return nil, status.Error(codes.Unavailable, "account service error")
	}

	// Fetch ordered products from the catalog
	productIDs := make([]string, 0, len(r.Products))
	for _, p := range r.Products {
		productIDs = append(productIDs, p.ProductId)
	}
	catalogProducts, _, err := s.catalogClient.GetProducts(ctx, productIDs, "", 0, 0)
	if err != nil {
		log.Printf("Error getting products: %v", err)
		return nil, err
	}

	quantities := make(map[string]uint32, len(r.Products))
	for _, p := range r.Products {
		if p.Quantity == 0 {
			return nil, status.Errorf(codes.InvalidArgument, "quantity for product %s must be greater than 0", p.ProductId)
		}
		quantities[p.ProductId] += p.Quantity
	}

	products := make([]OrderedProduct, 0, len(catalogProducts))
	for _, p := range catalogProducts {
		qty := quantities[p.ID]
		if qty == 0 {
			continue
		}
		products = append(products, OrderedProduct{
			ID:          p.ID,
			Name:        p.Name,
			Description: p.Description,
			Price:       p.Price,
			Quantity:    qty,
		})
	}
	if len(products) == 0 {
		return nil, status.Error(codes.InvalidArgument, "no valid products in order")
	}

	o, err := s.service.PostOrder(ctx, r.AccountId, products)
	if err != nil {
		log.Printf("Error posting order: %v", err)
		return nil, err
	}

	return &pb.PostOrderResponse{Order: toProtoOrder(*o)}, nil
}

func (s *grpcServer) GetOrdersForAccount(ctx context.Context, r *pb.GetOrdersForAccountRequest) (*pb.GetOrdersForAccountResponse, error) {
	accountOrders, err := s.service.GetOrdersForAccount(ctx, r.AccountId)
	if err != nil {
		log.Printf("Error getting orders: %v", err)
		return nil, err
	}
	if len(accountOrders) == 0 {
		// Without IDs, catalog's GetProducts would list the whole catalog
		return &pb.GetOrdersForAccountResponse{Orders: []*pb.Order{}}, nil
	}

	// Collect unique product IDs to enrich products with catalog data
	seen := map[string]bool{}
	productIDs := []string{}
	for _, o := range accountOrders {
		for _, p := range o.Products {
			if !seen[p.ID] {
				seen[p.ID] = true
				productIDs = append(productIDs, p.ID)
			}
		}
	}

	catalogProducts, _, err := s.catalogClient.GetProducts(ctx, productIDs, "", 0, 0)
	if err != nil {
		log.Printf("Error getting products: %v", err)
		return nil, err
	}
	byID := make(map[string]catalog.Product, len(catalogProducts))
	for _, p := range catalogProducts {
		byID[p.ID] = p
	}

	orders := make([]*pb.Order, 0, len(accountOrders))
	for _, o := range accountOrders {
		for i, p := range o.Products {
			if cp, ok := byID[p.ID]; ok {
				o.Products[i].Name = cp.Name
				o.Products[i].Description = cp.Description
				o.Products[i].Price = cp.Price
			}
		}
		orders = append(orders, toProtoOrder(o))
	}

	return &pb.GetOrdersForAccountResponse{Orders: orders}, nil
}

func toProtoOrder(o Order) *pb.Order {
	products := make([]*pb.OrderedProduct, 0, len(o.Products))
	for _, p := range o.Products {
		products = append(products, &pb.OrderedProduct{
			Id:          p.ID,
			Name:        p.Name,
			Description: p.Description,
			Price:       p.Price,
			Quantity:    p.Quantity,
		})
	}
	return &pb.Order{
		Id:         o.ID,
		CreatedAt:  o.CreatedAt.Unix(),
		AccountId:  o.AccountID,
		TotalPrice: o.TotalPrice,
		Products:   products,
	}
}
