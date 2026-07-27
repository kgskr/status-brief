FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /out/status-brief ./cmd/status-brief

# distroless/static ships CA certificates (needed for Slack/LLM TLS) and nothing else.
FROM gcr.io/distroless/static-debian12:nonroot
LABEL org.opencontainers.image.source="https://github.com/kgskr/status-brief"
COPY --from=build /out/status-brief /status-brief
USER nonroot
ENTRYPOINT ["/status-brief"]
