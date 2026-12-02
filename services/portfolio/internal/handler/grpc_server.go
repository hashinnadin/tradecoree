package handler

import (
	"google.golang.org/grpc"
	"google.golang.org/grpc/health"
	"google.golang.org/grpc/health/grpc_health_v1"
)

const portfolioServiceName = "portfolio.v1.PortfolioService"

func NewGRPCServer(tradingDNSName string, options ...grpc.ServerOption) (*grpc.Server, *health.Server) {
	healthServer := health.NewServer()
	healthServer.SetServingStatus("", grpc_health_v1.HealthCheckResponse_SERVING)
	healthServer.SetServingStatus(portfolioServiceName, grpc_health_v1.HealthCheckResponse_SERVING)

	options = append(options, grpc.UnaryInterceptor(TradingAuthorizationUnaryInterceptor(tradingDNSName)))
	server := grpc.NewServer(options...)
	grpc_health_v1.RegisterHealthServer(server, healthServer)
	return server, healthServer
}
