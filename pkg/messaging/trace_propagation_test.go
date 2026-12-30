package messaging

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/colibriproject-dev/colibri-sdk-go/pkg/base/monitoring"
	colibrimonitoringbase "github.com/colibriproject-dev/colibri-sdk-go/pkg/base/monitoring/colibri-monitoring-base"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

// tracingMonitoring starts real spans, delegating everything else to the no-op
// implementation.
type tracingMonitoring struct {
	colibrimonitoringbase.Monitoring
	tracer trace.Tracer
}

func (m *tracingMonitoring) StartTransaction(ctx context.Context, name string, _ colibrimonitoringbase.SpanKind) (any, context.Context) {
	ctx, span := m.tracer.Start(ctx, name)
	return span, ctx
}

func (m *tracingMonitoring) EndTransaction(txn any)        { txn.(trace.Span).End() }
func (m *tracingMonitoring) EndTransactionSegment(txn any) { txn.(trace.Span).End() }

func installTracing(t *testing.T) (*tracetest.SpanRecorder, trace.Tracer) {
	t.Helper()

	recorder := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	tracer := tp.Tracer("test")
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
	t.Cleanup(monitoring.ReplaceInstance(&tracingMonitoring{colibrimonitoringbase.NewOthers(), tracer}))

	previous := otel.GetTextMapPropagator()
	t.Cleanup(func() { otel.SetTextMapPropagator(previous) })
	otel.SetTextMapPropagator(propagation.TraceContext{})

	return recorder, tracer
}

// loopbackMessaging delivers what is published to the consumer the way a broker does:
// serialized, so only what the envelope carries gets across.
type loopbackMessaging struct {
	*fakeMessaging
}

func (l *loopbackMessaging) producer(_ context.Context, _ *Producer, msg *ProviderMessage) error {
	var received ProviderMessage
	if err := json.Unmarshal([]byte(msg.String()), &received); err != nil {
		return err
	}
	l.ch <- &received
	return nil
}

func TestTracePropagation(t *testing.T) {
	consumeOne := func(t *testing.T, send func()) trace.SpanContext {
		t.Helper()

		consumed := make(chan trace.SpanContext, 1)
		c := startFakeConsumer(t, "orders-queue", func(ctx context.Context, _ *ProviderMessage) error {
			consumed <- trace.SpanContextFromContext(ctx)
			return nil
		})
		send()

		select {
		case sc := <-consumed:
			closeWithin(t, c, 5*time.Second)
			return sc
		case <-time.After(2 * time.Second):
			t.Fatal("the message was not processed")
			return trace.SpanContext{}
		}
	}

	t.Run("Should make the consumer span a child of the producer span", func(t *testing.T) {
		f := setupMessagingTest(t)
		setInstance(&loopbackMessaging{f})
		recorder, tracer := installTracing(t)

		ctx, root := tracer.Start(context.Background(), "request")
		sc := consumeOne(t, func() {
			require.NoError(t, NewProducer("orders-topic").Publish(ctx, "created", map[string]string{"id": "1"}))
		})
		root.End()

		spans := map[string]sdktrace.ReadOnlySpan{}
		for _, s := range recorder.Ended() {
			spans[s.Name()] = s
		}
		producer, consumer := spans[messagingProducerTransaction], spans["consumer-orders-queue"]
		require.NotNil(t, producer)
		require.NotNil(t, consumer)

		assert.Equal(t, root.SpanContext().TraceID(), sc.TraceID())
		assert.Equal(t, root.SpanContext().SpanID(), producer.Parent().SpanID())
		assert.Equal(t, producer.SpanContext().SpanID(), consumer.Parent().SpanID())
		assert.True(t, consumer.Parent().IsRemote())
	})

	t.Run("Should start a new trace when the message has no valid trace context", func(t *testing.T) {
		for _, traceContext := range []map[string]string{nil, {"traceparent": "invalid"}} {
			f := setupMessagingTest(t)
			recorder, _ := installTracing(t)

			msg := NewConsumerMessage("created", nil, nil, nil)
			msg.TraceContext = traceContext
			sc := consumeOne(t, func() { f.ch <- msg })

			assert.True(t, sc.IsValid())
			require.Len(t, recorder.Ended(), 1)
			assert.False(t, recorder.Ended()[0].Parent().IsValid())
		}
	})

	t.Run("Should leave the trace context out of the envelope without tracing", func(t *testing.T) {
		msg := &ProviderMessage{TraceContext: injectTraceContext(context.Background())}

		assert.NotContains(t, msg.String(), "traceContext")
	})
}
