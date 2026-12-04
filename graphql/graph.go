package main

import (
	"net/http"

	"github.com/99designs/gqlgen/graphql"
	"github.com/99designs/gqlgen/graphql/handler"
	"github.com/amir1226/mini-ecommerce/account"
	"github.com/amir1226/mini-ecommerce/catalog"
	"github.com/amir1226/mini-ecommerce/order"
)

type Server struct {
	accountClient *account.Client
	catalogClient *catalog.Client
	orderClient   *order.Client
	tokens        *account.Tokens
}

// NewGraphQLServer connects to the services. tokens verifies the tokens that the
// account service issues.
func NewGraphQLServer(accountUrl, catalogUrl, orderUrl string, tokens *account.Tokens) (*Server, error) {
	// Initialize gRPC clients for each service
	accountClient, err := account.NewClient(accountUrl)
	if err != nil {
		return nil, err
	}
	catalogClient, err := catalog.NewClient(catalogUrl)
	if err != nil {
		accountClient.Close()
		return nil, err
	}
	orderClient, err := order.NewClient(orderUrl)
	if err != nil {
		accountClient.Close()
		catalogClient.Close()
		return nil, err
	}

	return &Server{
		accountClient: accountClient,
		catalogClient: catalogClient,
		orderClient:   orderClient,
		tokens:        tokens,
	}, nil
}

func (s *Server) Close() {
	s.accountClient.Close()
	s.catalogClient.Close()
	s.orderClient.Close()
}

func (s *Server) Mutation() MutationResolver {
	return &mutationResolver{server: s}
}

func (s *Server) Query() QueryResolver {
	return &queryResolver{server: s}
}

func (s *Server) Account() AccountResolver {
	return &accountResolver{server: s}
}

func (s *Server) ToExecutableSchema() graphql.ExecutableSchema {
	return NewExecutableSchema(Config{Resolvers: s})
}

// Handler serves GraphQL requests, with the sender identified by its token
func (s *Server) Handler() http.Handler {
	return authMiddleware(s.tokens, handler.NewDefaultServer(s.ToExecutableSchema()))
}
