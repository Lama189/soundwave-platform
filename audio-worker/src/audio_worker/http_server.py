import asyncio
import contextlib
import json
import logging
from collections.abc import Callable

from prometheus_client import CONTENT_TYPE_LATEST, generate_latest

logger = logging.getLogger(__name__)


async def start_observability_server(
    port: int,
    is_healthy: Callable[[], bool],
) -> asyncio.AbstractServer:
    async def handle_client(reader: asyncio.StreamReader, writer: asyncio.StreamWriter) -> None:
        try:
            raw_request = await asyncio.wait_for(reader.readuntil(b"\r\n\r\n"), timeout=5.0)
            request_line = raw_request.split(b"\r\n", 1)[0].decode("ascii", errors="ignore")
            parts = request_line.split(" ")
            method = parts[0] if len(parts) > 0 else ""
            path = parts[1].split("?", 1)[0] if len(parts) > 1 else ""

            if method == "GET" and path == "/metrics":
                body = generate_latest()
                status_line = "200 OK"
                content_type = CONTENT_TYPE_LATEST
            elif method == "GET" and path == "/healthz":
                if is_healthy():
                    body = json.dumps({"status": "ok"}).encode("utf-8")
                    status_line = "200 OK"
                else:
                    body = json.dumps({"status": "unhealthy", "dependency": "rabbitmq"}).encode("utf-8")
                    status_line = "503 Service Unavailable"
                content_type = "application/json"
            else:
                body = b"Not Found"
                status_line = "404 Not Found"
                content_type = "text/plain"

            headers = (
                f"HTTP/1.1 {status_line}\r\n"
                f"Content-Type: {content_type}\r\n"
                f"Content-Length: {len(body)}\r\n"
                "Connection: close\r\n\r\n"
            ).encode("ascii")
            writer.write(headers + body)
            await writer.drain()
        except (TimeoutError, ConnectionError, OSError, asyncio.IncompleteReadError) as exc:
            logger.debug("Observability HTTP request closed: %s", exc)
        finally:
            writer.close()
            with contextlib.suppress(ConnectionError, OSError):
                await writer.wait_closed()

    return await asyncio.start_server(handle_client, host="0.0.0.0", port=port)
