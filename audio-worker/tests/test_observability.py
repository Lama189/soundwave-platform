import asyncio
import json
import unittest

from audio_worker.http_server import start_observability_server
from audio_worker.tracing import extract_amqp_context


async def http_get(port: int, path: str) -> tuple[int, bytes]:
    reader, writer = await asyncio.open_connection("127.0.0.1", port)
    writer.write(f"GET {path} HTTP/1.1\r\nHost: localhost\r\n\r\n".encode("ascii"))
    await writer.drain()
    raw = await reader.read()
    writer.close()
    await writer.wait_closed()
    header_block, _, body = raw.partition(b"\r\n\r\n")
    status_code = int(header_block.split(b"\r\n", 1)[0].split(b" ")[1])
    return status_code, body


class ObservabilityTests(unittest.IsolatedAsyncioTestCase):
    async def test_observability_server_endpoints(self) -> None:
        healthy = True
        server = await start_observability_server(0, lambda: healthy)
        port = server.sockets[0].getsockname()[1]

        try:
            code, body = await http_get(port, "/healthz")
            self.assertEqual(code, 200)
            self.assertEqual(json.loads(body)["status"], "ok")

            healthy = False
            code, body = await http_get(port, "/healthz")
            self.assertEqual(code, 503)
            self.assertEqual(json.loads(body)["status"], "unhealthy")

            code, body = await http_get(port, "/metrics")
            self.assertEqual(code, 200)
            self.assertIn(b"audio_worker_tasks_total", body)

            code, _ = await http_get(port, "/missing")
            self.assertEqual(code, 404)
        finally:
            server.close()
            await server.wait_closed()

    def test_extract_amqp_context_handles_empty(self) -> None:
        ctx = extract_amqp_context(None)
        self.assertIsNotNone(ctx)
