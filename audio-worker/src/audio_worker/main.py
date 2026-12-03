import asyncio
import logging
import signal

import aio_pika

from audio_worker.config import settings
from audio_worker.http_server import start_observability_server
from audio_worker.infrastructure.broker.consumer import AudioWorkerConsumer
from audio_worker.infrastructure.broker.publisher import RabbitMQEventPublisher
from audio_worker.infrastructure.media import AudioProbe, FFmpegTranscoder
from audio_worker.infrastructure.storage import MinioStorageClient
from audio_worker.logging_config import setup_logging
from audio_worker.service import AudioProcessor
from audio_worker.tracing import init_tracer


async def main() -> None:
    setup_logging(settings.log_level, settings.log_format)
    logger = logging.getLogger("audio_worker")
    logger.info("Starting Audio Worker...")

    shutdown_tracer = init_tracer(
        service_name="audio-worker",
        endpoint=settings.otel_exporter_otlp_endpoint,
        enabled=settings.otel_enabled,
        sample_rate=settings.otel_sample_rate,
    )

    storage = MinioStorageClient()
    await storage.ensure_buckets()

    logger.info("Connecting to RabbitMQ: %s", settings.rabbitmq_url)
    connection = await aio_pika.connect_robust(settings.rabbitmq_url)

    channel = await connection.channel()
    publisher = RabbitMQEventPublisher(channel)

    prober = AudioProbe()
    transcoder = FFmpegTranscoder()
    processor = AudioProcessor(
        storage=storage,
        prober=prober,
        transcoder=transcoder,
        temp_dir=settings.temp_dir,
    )

    consumer = AudioWorkerConsumer(
        connection=connection,
        processor=processor,
        publisher=publisher,
    )
    await consumer.start()

    http_server = await start_observability_server(
        port=settings.metrics_port,
        is_healthy=lambda: not connection.is_closed,
    )
    logger.info("HTTP observability server listening on port %d", settings.metrics_port)

    stop_event = asyncio.Event()
    loop = asyncio.get_running_loop()

    for sig in (signal.SIGINT, signal.SIGTERM):
        loop.add_signal_handler(sig, stop_event.set)

    logger.info("Audio Worker has been successfully started and is awaiting tasks.")
    await stop_event.wait()

    logger.info("Termination signal received. Stopping the service...")
    http_server.close()
    await http_server.wait_closed()
    await consumer.close()
    await channel.close()
    await connection.close()
    shutdown_tracer()
    logger.info("Audio Worker has been shut down correctly.")


if __name__ == "__main__":
    try:
        asyncio.run(main())
    except (KeyboardInterrupt, SystemExit):
        pass
