# syntax=docker/dockerfile:1
FROM golang:1.24-alpine AS build
ARG GOPROXY=https://proxy.golang.org,direct
ARG VERSION=dev
ENV GOPROXY=${GOPROXY} CGO_ENABLED=0
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN go build -trimpath -ldflags "-s -w -X github.com/caoergou/portico/internal/gateway.Version=${VERSION}" -o /out/portico ./cmd/portico \
 && mkdir -p /out/data

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/portico /usr/local/bin/portico
COPY plugins /etc/portico/plugins
COPY examples/demo/plugins /etc/portico/demo-plugins
COPY examples/demo/skills /etc/portico/skills
COPY examples/demo/portico.yaml /etc/portico/portico.yaml
COPY --from=build --chown=65532:65532 /out/data /var/lib/portico
ENV PORTICO_CONFIG=/etc/portico/portico.yaml \
    PORTICO_PLUGINS=/etc/portico/plugins \
    PORTICO_DEMO_PLUGINS=/etc/portico/demo-plugins \
    PORTICO_LEDGER=/var/lib/portico/ledger.jsonl
EXPOSE 8080
HEALTHCHECK --interval=15s --timeout=4s --retries=3 CMD ["portico", "healthcheck"]
USER 65532:65532
ENTRYPOINT ["portico"]
CMD ["serve"]
