FROM rust:latest AS build
WORKDIR /src
COPY engines/quality-engine ./engines/quality-engine
COPY configs ./configs
COPY packages/contracts ./packages/contracts
RUN cd engines/quality-engine && cargo build --locked --release --bin quality-engine-server
FROM debian:stable-slim
WORKDIR /app
COPY --from=build /src/engines/quality-engine/target/release/quality-engine-server /usr/local/bin/quality-engine-server
COPY configs ./configs
EXPOSE 8082
CMD ["quality-engine-server"]
