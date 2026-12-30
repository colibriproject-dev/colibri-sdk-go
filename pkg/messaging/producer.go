package messaging

import (
	"context"
	"uuid"

	"github.com/colibriproject-dev/colibri-sdk-go/pkg/base/config"
	"github.com/colibriproject-dev/colibri-sdk-go/pkg/base/logging"
	"github.com/colibriproject-dev/colibri-sdk-go/pkg/base/monitoring"
	colibrimonitoringbase "github.com/colibriproject-dev/colibri-sdk-go/pkg/base/monitoring/colibri-monitoring-base"
	"github.com/colibriproject-dev/colibri-sdk-go/pkg/base/security"
)

type Producer struct {
	topic       string
	metricAttrs producerAttrs
}

func NewProducer(topicName string) *Producer {
	return &Producer{topic: topicName, metricAttrs: newProducerAttrs(topicName)}
}

func (p *Producer) Publish(ctx context.Context, action string, message any) error {
	// read once through the accessor: the module may be swapped or shut down while a handler
	// still draining publishes, and a direct read of the global would race with it
	provider := moduleInstance()
	if provider == nil {
		logging.Fatal(context.Background()).Msg(messagingNotInitialized)
	}

	correlationID := ctx.Value(logging.CorrelationIDParam)
	if correlationID == nil {
		correlationID = uuid.New().String()
	}

	txn, txnCtx := monitoring.StartTransaction(ctx, messagingProducerTransaction, colibrimonitoringbase.SpanKindProducer)
	monitoring.AddTransactionAttribute(txn, "topic", p.topic)
	monitoring.AddTransactionAttribute(txn, "correlationId", correlationID.(string))
	monitoring.AddTransactionAttribute(txn, "action", action)
	defer monitoring.EndTransaction(txn)

	msg := &ProviderMessage{
		ID:            uuid.New(),
		Origin:        config.APP_NAME,
		Action:        action,
		Message:       message,
		AuthContext:   security.GetAuthenticationContext(ctx),
		CorrelationID: correlationID.(string),
		TraceContext:  injectTraceContext(txnCtx),
	}

	system, _ := brokerSystems()
	addMessagingAttributes(txn, system, p.topic, operationTypeSend, operationNamePublish, msg.ID.String())

	err := provider.producer(ctx, p, msg)
	p.recordPublished(ctx, err)
	if err != nil {
		logging.Error(ctx).Err(err).Msgf(couldNotSendMsg, msg.ID, p.topic)
		monitoring.NoticeError(txn, err)
		return err
	}

	return nil
}
