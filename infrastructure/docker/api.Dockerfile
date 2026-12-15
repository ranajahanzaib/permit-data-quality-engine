FROM golang:latest AS build
WORKDIR /src/services/api
COPY packages/telemetry-go /src/packages/telemetry-go
COPY services/api/go.mod services/api/go.sum ./
RUN go mod download
COPY services/api ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/api .
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/api /usr/local/bin/permitsignal-api
ENTRYPOINT ["/usr/local/bin/permitsignal-api"]
