import json
import logging

from aio_pika import DeliveryMode, Message
from aio_pika.abc import AbstractChannel, AbstractExchange
from opentelemetry import trace

from audio_worker.config import settings
from audio_worker.domain.models import ProcessingFailure, ProcessingResult
from audio_worker.tracing import inject_amqp_headers

logger = logging.getLogger(__name__)
tracer = trace.get_tracer("audio-worker")


class RabbitMQEventPublisher:

    def __init__(self, channel: AbstractChannel) -> None:
        self._channel = channel
        self._exchange: AbstractExchange | None = None

    async def _get_exchange(self) -> AbstractExchange:
        if self._exchange is None:
            self._exchange = await self._channel.declare_exchange(
                settings.rabbitmq_exchange, type="topic", durable=True
            )
        return self._exchange

    async def publish_processed(self, result: ProcessingResult) -> None:
        routing_key = "track.processed"
        with tracer.start_as_current_span(f"amqp.publish {routing_key}"):
            exchange = await self._get_exchange()

            payload = {
                "track_id": str(result.track_id),
                "duration_seconds": result.duration_seconds,
                "file_key": result.file_key,
                "preview_key": result.preview_key,
                "cover_key": result.cover_key,
            }

            body = json.dumps(payload).encode("utf-8")
            message = Message(
                body=body,
                content_type="application/json",
                delivery_mode=DeliveryMode.PERSISTENT,
                message_id=str(result.track_id),
                type=routing_key,
                headers=inject_amqp_headers(),
            )

            await exchange.publish(message, routing_key=routing_key)
            logger.info(
                "Event %s published to exchange %s (track_id=%s)",
                routing_key,
                settings.rabbitmq_exchange,
                result.track_id,
            )

    async def publish_failed(self, failure: ProcessingFailure) -> None:
        routing_key = "track.processing_failed"
        with tracer.start_as_current_span(f"amqp.publish {routing_key}"):
            exchange = await self._get_exchange()

            payload = {
                "track_id": str(failure.track_id),
                "error_message": failure.error_message,
            }

            body = json.dumps(payload).encode("utf-8")
            message = Message(
                body=body,
                content_type="application/json",
                delivery_mode=DeliveryMode.PERSISTENT,
                message_id=str(failure.track_id),
                type=routing_key,
                headers=inject_amqp_headers(),
            )

            await exchange.publish(message, routing_key=routing_key)
            logger.warning(
                "Event %s published to exchange %s (track_id=%s, error=%s)",
                routing_key,
                settings.rabbitmq_exchange,
                failure.track_id,
                failure.error_message,
            )
