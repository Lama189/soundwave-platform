package v1_test

import (
	"context"
	"testing"
	"time"

	orderpb "github.com/Lama189/soundwave-platform/gen/go/order/v1"
	v1 "github.com/Lama189/soundwave-platform/order-service/internal/delivery/grpc"
	"github.com/Lama189/soundwave-platform/order-service/internal/domain"
	"github.com/Lama189/soundwave-platform/order-service/internal/service/order"
	"github.com/Lama189/soundwave-platform/pkg/itemtype"
	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type mockOrderService struct {
	createFn func(ctx context.Context, input order.CreateOrderDTO) (*order.OrderOutputDTO, error)
	payFn    func(ctx context.Context, input order.PayOrderDTO) (*order.OrderOutputDTO, error)
	getFn    func(ctx context.Context, input order.GetOrderDTO) (*order.OrderOutputDTO, error)
	listFn   func(ctx context.Context, input order.ListBuyerOrdersDTO) (*order.ListOrdersOutputDTO, error)
	cancelFn func(ctx context.Context, input order.CancelOrderDTO) (*order.OrderOutputDTO, error)
}

func (m *mockOrderService) CreateOrder(ctx context.Context, input order.CreateOrderDTO) (*order.OrderOutputDTO, error) {
	return m.createFn(ctx, input)
}
func (m *mockOrderService) PayOrder(ctx context.Context, input order.PayOrderDTO) (*order.OrderOutputDTO, error) {
	return m.payFn(ctx, input)
}
func (m *mockOrderService) GetOrder(ctx context.Context, input order.GetOrderDTO) (*order.OrderOutputDTO, error) {
	return m.getFn(ctx, input)
}
func (m *mockOrderService) ListBuyerOrders(ctx context.Context, input order.ListBuyerOrdersDTO) (*order.ListOrdersOutputDTO, error) {
	return m.listFn(ctx, input)
}
func (m *mockOrderService) CancelOrder(ctx context.Context, input order.CancelOrderDTO) (*order.OrderOutputDTO, error) {
	return m.cancelFn(ctx, input)
}

func TestOrderGRPCServer(t *testing.T) {
	orderID := uuid.New()
	buyerID := uuid.New()
	paymentID := uuid.New()
	itemID := uuid.New()
	now := time.Now().UTC()

	sample := &order.OrderOutputDTO{
		ID:          orderID,
		BuyerUserID: buyerID,
		TotalAmount: 1000,
		Currency:    "USD",
		Status:      domain.OrderStatusPendingPayment,
		Items: []order.OrderItemOutputDTO{
			{ID: uuid.New(), ItemType: itemtype.Track, ItemID: itemID, Price: 1000, Currency: "USD"},
		},
		CreatedAt: now,
		UpdatedAt: now,
	}

	srv := v1.NewOrderGRPCServer(&mockOrderService{
		createFn: func(_ context.Context, _ order.CreateOrderDTO) (*order.OrderOutputDTO, error) {
			return sample, nil
		},
		getFn: func(_ context.Context, input order.GetOrderDTO) (*order.OrderOutputDTO, error) {
			if input.OrderID != orderID {
				return nil, domain.ErrNotFound
			}
			return sample, nil
		},
		payFn: func(_ context.Context, _ order.PayOrderDTO) (*order.OrderOutputDTO, error) {
			paid := *sample
			paid.Status = domain.OrderStatusProcessing
			return &paid, nil
		},
		cancelFn: func(_ context.Context, _ order.CancelOrderDTO) (*order.OrderOutputDTO, error) {
			cancelled := *sample
			cancelled.Status = domain.OrderStatusCancelled
			return &cancelled, nil
		},
		listFn: func(_ context.Context, _ order.ListBuyerOrdersDTO) (*order.ListOrdersOutputDTO, error) {
			return &order.ListOrdersOutputDTO{Orders: []*order.OrderOutputDTO{sample}}, nil
		},
	})

	if _, err := srv.CreateOrder(context.Background(), &orderpb.CreateOrderRequest{}); status.Code(err) != codes.InvalidArgument {
		t.Errorf("expected InvalidArgument on empty buyer, got %v", status.Code(err))
	}

	created, err := srv.CreateOrder(context.Background(), &orderpb.CreateOrderRequest{
		BuyerUserId: buyerID.String(),
		Items: []*orderpb.CreateOrderItem{
			{ItemType: "track", ItemId: itemID.String()},
		},
	})
	if err != nil || created.GetOrder().GetId() != orderID.String() {
		t.Fatalf("CreateOrder() failed: %v", err)
	}

	if _, err := srv.GetOrder(context.Background(), &orderpb.GetOrderRequest{OrderId: uuid.NewString()}); status.Code(err) != codes.NotFound {
		t.Errorf("expected NotFound, got %v", status.Code(err))
	}

	paid, err := srv.PayOrder(context.Background(), &orderpb.PayOrderRequest{
		OrderId:   orderID.String(),
		PaymentId: paymentID.String(),
	})
	if err != nil || paid.GetOrder().GetStatus() != string(domain.OrderStatusProcessing) {
		t.Fatalf("PayOrder() failed: %v", err)
	}

	buyerIDStr := buyerID.String()
	cancelled, err := srv.CancelOrder(context.Background(), &orderpb.CancelOrderRequest{
		OrderId:     orderID.String(),
		BuyerUserId: &buyerIDStr,
	})
	if err != nil || cancelled.GetOrder().GetStatus() != string(domain.OrderStatusCancelled) {
		t.Fatalf("CancelOrder() failed: %v", err)
	}

	list, err := srv.ListBuyerOrders(context.Background(), &orderpb.ListBuyerOrdersRequest{
		BuyerUserId: buyerID.String(),
		Limit:       10,
	})
	if err != nil || len(list.GetOrders()) != 1 {
		t.Fatalf("ListBuyerOrders() failed: %v", err)
	}
}
