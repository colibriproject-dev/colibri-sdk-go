package messaging

import (
	"context"

	"github.com/colibriproject-dev/colibri-sdk-go/pkg/base/config"
	"github.com/colibriproject-dev/colibri-sdk-go/pkg/base/monitoring"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
)

// OpenTelemetry messaging semantic conventions. Backends name producer and consumer
// transactions from these attributes, not from the span name.
//
// messaging.operation is the semconv 1.24 attribute, since split into
// messaging.operation.type and .name. New Relic still names consumer transactions from it,
// as OtherTransaction/consumer/<messaging.operation>/<messaging.destination.name>, and
// reports "OtherTransaction/consumer/unknown" when it is missing, whatever else the span
// carries. Both are sent until New Relic reads the current attributes.
const (
	attrMessagingSystem          = "messaging.system"
	attrMessagingDestinationName = "messaging.destination.name"
	attrMessagingOperationType   = "messaging.operation.type"
	attrMessagingOperationName   = "messaging.operation.name"
	attrMessagingOperationLegacy = "messaging.operation"
	attrMessagingMessageID       = "messaging.message.id"

	operationTypeSend    = "send"
	operationTypeProcess = "process"
	operationNamePublish = "publish"
	operationNameProcess = "process"

	systemRabbitMQ  = "rabbitmq"
	systemAWSSNS    = "aws.sns"
	systemAWSSQS    = "aws_sqs"
	systemGCPPubSub = "gcp_pubsub"
)

// brokerSystems returns the messaging.system of the configured broker on each side. AWS
// publishes to SNS and consumes from SQS, so the two sides differ there. It mirrors
// newProvider and returns empty values when no supported broker is configured.
func brokerSystems() (publish, consume string) {
	if config.COLIBRI_MESSAGING == config.MESSAGING_RABBITMQ {
		return systemRabbitMQ, systemRabbitMQ
	}

	switch config.CLOUD {
	case config.CLOUD_AWS:
		return systemAWSSNS, systemAWSSQS
	case config.CLOUD_GCP, config.CLOUD_FIREBASE:
		return systemGCPPubSub, systemGCPPubSub
	}

	return "", ""
}

// addMessagingAttributes describes a producer or consumer transaction with the messaging
// semantic conventions. An unknown system is left out rather than reported as empty.
func addMessagingAttributes(txn any, system, destination, operationType, operationName, messageID string) {
	if system != "" {
		monitoring.AddTransactionAttribute(txn, attrMessagingSystem, system)
	}
	monitoring.AddTransactionAttribute(txn, attrMessagingDestinationName, destination)
	monitoring.AddTransactionAttribute(txn, attrMessagingOperationType, operationType)
	monitoring.AddTransactionAttribute(txn, attrMessagingOperationName, operationName)
	monitoring.AddTransactionAttribute(txn, attrMessagingOperationLegacy, operationName)
	monitoring.AddTransactionAttribute(txn, attrMessagingMessageID, messageID)
}

// injectTraceContext returns the trace context of ctx in the format of the global
// propagator, or nil when there is none to propagate.
func injectTraceContext(ctx context.Context) map[string]string {
	carrier := propagation.MapCarrier{}
	otel.GetTextMapPropagator().Inject(ctx, carrier)
	if len(carrier) == 0 {
		return nil
	}

	return carrier
}

// extractTraceContext returns ctx with the trace context received in a message as the remote
// parent. Without a valid one ctx is returned as is, and the consumer starts its own trace.
func extractTraceContext(ctx context.Context, traceContext map[string]string) context.Context {
	return otel.GetTextMapPropagator().Extract(ctx, propagation.MapCarrier(traceContext))
}
