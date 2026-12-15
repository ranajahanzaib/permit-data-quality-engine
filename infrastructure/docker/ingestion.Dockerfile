FROM golang:latest AS build
WORKDIR /src/services/ingestion
COPY packages/telemetry-go /src/packages/telemetry-go
COPY services/ingestion/go.mod services/ingestion/go.sum ./
RUN go mod download
COPY services/ingestion ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/ingestion ./cmd/ingestion
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/ingestion /usr/local/bin/ingestion
WORKDIR /app
ENTRYPOINT ["/usr/local/bin/ingestion"]
CMD ["discover","all"]
