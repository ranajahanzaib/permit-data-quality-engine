FROM python:3.12-slim
WORKDIR /app
RUN pip install --no-cache-dir uv
COPY services/analytics/pyproject.toml services/analytics/uv.lock ./
COPY services/analytics/permitsignal_analytics ./permitsignal_analytics
RUN uv sync --locked --no-dev
ENV ANALYTICS_BIND=0.0.0.0:8083 ANALYTICS_SNAPSHOT_DIR=/snapshots
CMD ["/app/.venv/bin/python", "-m", "permitsignal_analytics.query_service"]
