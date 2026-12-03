import json
import unittest
from unittest.mock import AsyncMock, MagicMock
from uuid import uuid4

from audio_worker.domain.exceptions import AudioWorkerError, InvalidAudioFormatError
from audio_worker.domain.models import ProcessingResult
from audio_worker.infrastructure.broker.consumer import AudioWorkerConsumer


def make_message(body: bytes) -> MagicMock:
    msg = MagicMock()
    msg.body = body
    msg.headers = {}
    msg.routing_key = "track.uploaded"
    msg.ack = AsyncMock()
    msg.nack = AsyncMock()
    return msg


class AudioWorkerConsumerTests(unittest.IsolatedAsyncioTestCase):
    async def test_handle_message_success(self) -> None:
        track_id = uuid4()
        processor = MagicMock()
        processor.process = AsyncMock(
            return_value=ProcessingResult(
                track_id=track_id,
                duration_seconds=120,
                file_key="audio/1.mp3",
                preview_key="preview/1.mp3",
                cover_key=None,
            )
        )
        publisher = MagicMock()
        publisher.publish_processed = AsyncMock()
        publisher.publish_failed = AsyncMock()

        consumer = AudioWorkerConsumer(connection=MagicMock(), processor=processor, publisher=publisher)
        msg = make_message(
            json.dumps(
                {
                    "track_id": str(track_id),
                    "artist_id": str(uuid4()),
                    "raw_key": "raw/audio/1.wav",
                }
            ).encode("utf-8")
        )

        await consumer._handle_message(msg)

        processor.process.assert_awaited_once()
        publisher.publish_processed.assert_awaited_once()
        msg.ack.assert_awaited_once()
        msg.nack.assert_not_awaited()

    async def test_handle_message_invalid_format_publishes_failed(self) -> None:
        track_id = uuid4()
        processor = MagicMock()
        processor.process = AsyncMock(side_effect=InvalidAudioFormatError("corrupted file"))
        publisher = MagicMock()
        publisher.publish_processed = AsyncMock()
        publisher.publish_failed = AsyncMock()

        consumer = AudioWorkerConsumer(connection=MagicMock(), processor=processor, publisher=publisher)
        msg = make_message(
            json.dumps(
                {
                    "track_id": str(track_id),
                    "artist_id": str(uuid4()),
                    "raw_key": "raw/audio/bad.wav",
                }
            ).encode("utf-8")
        )

        await consumer._handle_message(msg)

        publisher.publish_failed.assert_awaited_once()
        msg.ack.assert_awaited_once()
        msg.nack.assert_not_awaited()

    async def test_handle_message_domain_error_requeues(self) -> None:
        processor = MagicMock()
        processor.process = AsyncMock(side_effect=AudioWorkerError("minio timeout"))
        publisher = MagicMock()

        consumer = AudioWorkerConsumer(connection=MagicMock(), processor=processor, publisher=publisher)
        msg = make_message(
            json.dumps(
                {
                    "track_id": str(uuid4()),
                    "artist_id": str(uuid4()),
                    "raw_key": "raw/audio/1.wav",
                }
            ).encode("utf-8")
        )

        await consumer._handle_message(msg)

        msg.nack.assert_awaited_once_with(requeue=True)
        msg.ack.assert_not_awaited()

    async def test_handle_message_invalid_json_acks(self) -> None:
        consumer = AudioWorkerConsumer(connection=MagicMock(), processor=MagicMock(), publisher=MagicMock())
        msg = make_message(b"not-json")

        await consumer._handle_message(msg)

        msg.ack.assert_awaited_once()
