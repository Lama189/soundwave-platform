from prometheus_client import Counter, Gauge, Histogram

audio_worker_tasks_total = Counter(
    name="audio_worker_tasks_total",
    documentation="Total number of audio processing tasks.",
    labelnames=("status",),
)

audio_worker_task_duration_seconds = Histogram(
    name="audio_worker_task_duration_seconds",
    documentation="Audio processing task duration in seconds.",
    labelnames=("stage",),
)

audio_worker_tasks_in_progress = Gauge(
    name="audio_worker_tasks_in_progress",
    documentation="Current audio processing tasks in progress.",
)
