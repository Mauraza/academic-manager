FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ cmd/
COPY internal/ internal/
COPY migrations/ migrations/
COPY web/ web/
RUN CGO_ENABLED=0 go build -trimpath -o /out/server ./cmd/server \
    && CGO_ENABLED=0 go build -trimpath -o /out/admin ./cmd/admin

FROM alpine:3.23
RUN apk add --no-cache ca-certificates tzdata \
    && addgroup -S -g 10001 academic \
    && adduser -S -D -H -u 10001 -G academic academic
COPY --from=build /out/server /out/admin /usr/local/bin/
COPY LICENSE /usr/share/licenses/academic-manager/LICENSE
COPY web/static/htmx.LICENSE /usr/share/licenses/academic-manager/htmx.LICENSE
COPY web/static/SUSE.OFL.txt /usr/share/licenses/academic-manager/SUSE.OFL.txt
USER 10001:10001
ENV HTTP_ADDR=0.0.0.0:8080
EXPOSE 8080
HEALTHCHECK --interval=10s --timeout=3s --start-period=10s --retries=3 \
    CMD wget -q -T 2 -O /dev/null http://127.0.0.1:8080/healthz || exit 1
ENTRYPOINT ["/usr/local/bin/server"]
