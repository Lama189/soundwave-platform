import tempfile
import unittest
from pathlib import Path
from types import SimpleNamespace
from uuid import uuid4

from audio_worker.domain.models import TrackUploadEvent
from audio_worker.service.processor import AudioProcessor


class FakeStorage:
    def __init__(self, with_cover: bool = True) -> None:
        self.with_cover = with_cover
        self.uploaded: list[str] = []

    async def download_raw_audio(self, raw_key: str, dest: Path) -> None:
        dest.write_bytes(b"raw-audio-bytes")

    async def upload_processed_audio(self, track_id: object, path: Path) -> str:
        self.uploaded.append("audio")
        return f"audio/{track_id}.mp3"

    async def upload_preview_audio(self, track_id: object, path: Path) -> str:
        self.uploaded.append("preview")
        return f"preview/{track_id}.mp3"

    async def upload_cover(self, track_id: object, path: Path) -> str:
        self.uploaded.append("cover")
        return f"covers/{track_id}.jpg"


class FakeProber:
    def __init__(self, has_cover: bool = True) -> None:
        self.has_cover = has_cover

    async def probe(self, file_path: Path) -> SimpleNamespace:
        return SimpleNamespace(
            format_name="mp3",
            duration_seconds=215,
            has_embedded_cover=self.has_cover,
        )


class FakeTranscoder:
    def __init__(self, has_cover: bool = True) -> None:
        self.has_cover = has_cover

    async def transcode(self, raw_path: Path, output_dir: Path, metadata: object) -> SimpleNamespace:
        output_dir.mkdir(parents=True, exist_ok=True)
        audio_path = output_dir / "full.mp3"
        preview_path = output_dir / "preview.mp3"
        audio_path.write_bytes(b"mp3")
        preview_path.write_bytes(b"preview")
        cover_path = None
        if self.has_cover:
            cover_path = output_dir / "cover.jpg"
            cover_path.write_bytes(b"jpg")
        return SimpleNamespace(
            audio_file_path=audio_path,
            preview_file_path=preview_path,
            cover_file_path=cover_path,
        )


class AudioProcessorTests(unittest.IsolatedAsyncioTestCase):
    async def test_process_with_cover_and_cleanup(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            temp_dir = Path(tmp)
            track_id = uuid4()
            storage = FakeStorage(with_cover=True)
            processor = AudioProcessor(
                storage=storage,
                prober=FakeProber(has_cover=True),
                transcoder=FakeTranscoder(has_cover=True),
                temp_dir=temp_dir,
            )

            result = await processor.process(
                TrackUploadEvent(track_id=track_id, artist_id=uuid4(), raw_key="raw/audio/test.wav")
            )

            self.assertEqual(result.track_id, track_id)
            self.assertEqual(result.duration_seconds, 215)
            self.assertEqual(result.file_key, f"audio/{track_id}.mp3")
            self.assertEqual(result.preview_key, f"preview/{track_id}.mp3")
            self.assertEqual(result.cover_key, f"covers/{track_id}.jpg")
            self.assertEqual(storage.uploaded, ["audio", "preview", "cover"])
            self.assertFalse((temp_dir / f"track_{track_id}").exists())

    async def test_process_without_cover(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            track_id = uuid4()
            storage = FakeStorage(with_cover=False)
            processor = AudioProcessor(
                storage=storage,
                prober=FakeProber(has_cover=False),
                transcoder=FakeTranscoder(has_cover=False),
                temp_dir=Path(tmp),
            )

            result = await processor.process(
                TrackUploadEvent(track_id=track_id, artist_id=uuid4(), raw_key="raw/audio/test.flac")
            )

            self.assertIsNone(result.cover_key)
            self.assertEqual(storage.uploaded, ["audio", "preview"])
