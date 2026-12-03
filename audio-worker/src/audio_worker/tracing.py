from collections.abc import Callable, Mapping
from typing import Any

from opentelemetry import context as otel_context
from opentelemetry import trace
from opentelemetry.exporter.otlp.proto.grpc.trace_exporter import OTLPSpanExporter
from opentelemetry.propagate import extract, inject
from opentelemetry.sdk.resources import Resource
from opentelemetry.sdk.trace import TracerProvider
from opentelemetry.sdk.trace.export import BatchSpanProcessor
from opentelemetry.sdk.trace.sampling import TraceIdRatioBased


def init_tracer(
    service_name: str,
    endpoint: str,
    enabled: bool = True,
    sample_rate: float = 1.0,
) -> Callable[[], None]:
    if not enabled or not endpoint:
        return lambda: None

    resource = Resource.create({"service.name": service_name})
    sampler = TraceIdRatioBased(sample_rate) if 0 < sample_rate < 1 else None
    provider = TracerProvider(resource=resource, sampler=sampler) if sampler else TracerProvider(resource=resource)
    exporter = OTLPSpanExporter(endpoint=endpoint, insecure=True)
    provider.add_span_processor(BatchSpanProcessor(exporter))
    trace.set_tracer_provider(provider)
    return provider.shutdown


def extract_amqp_context(headers: Mapping[str, Any] | None) -> otel_context.Context:
    if not headers:
        return otel_context.get_current()
    carrier: dict[str, str] = {}
    for k, v in headers.items():
        if isinstance(v, bytes):
            carrier[k] = v.decode("utf-8", errors="ignore")
        elif isinstance(v, str):
            carrier[k] = v
    return extract(carrier)


def inject_amqp_headers() -> dict[str, str]:
    carrier: dict[str, str] = {}
    inject(carrier)
    return carrier
