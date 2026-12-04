# Builds the pinned backend/frontend pair for the offline OSS Scanner.
FROM golang:1.27
ENV DEBIAN_FRONTEND=noninteractive \
    CGO_ENABLED=1 \
    GOFLAGS=-buildvcs=false
RUN apt-get update && apt-get install -y --no-install-recommends \
      ca-certificates git curl python3 sqlite3 \
    && rm -rf /var/lib/apt/lists/*
COPY --from=node:26-slim /usr/local/bin/node /usr/local/bin/node
COPY --from=node:26-slim /usr/local/lib/node_modules /usr/local/lib/node_modules
RUN ln -s ../lib/node_modules/npm/bin/npm-cli.js /usr/local/bin/npm \
    && useradd --uid 10001 --create-home scanner \
    && mkdir -p /src /go \
    && chown -R scanner:scanner /src /go
WORKDIR /src
COPY --chown=scanner:scanner go.mod go.sum main.go build-tags.sh build-node-agents.sh install.sh s-ui.sh s-ui.service entrypoint.sh /src/
COPY --chown=scanner:scanner antiabuse/ /src/antiabuse/
COPY --chown=scanner:scanner api/ /src/api/
COPY --chown=scanner:scanner app/ /src/app/
COPY --chown=scanner:scanner cmd/ /src/cmd/
COPY --chown=scanner:scanner config/ /src/config/
COPY --chown=scanner:scanner core/ /src/core/
COPY --chown=scanner:scanner cronjob/ /src/cronjob/
COPY --chown=scanner:scanner database/ /src/database/
COPY --chown=scanner:scanner logger/ /src/logger/
COPY --chown=scanner:scanner middleware/ /src/middleware/
COPY --chown=scanner:scanner network/ /src/network/
COPY --chown=scanner:scanner nodeagent/ /src/nodeagent/
COPY --chown=scanner:scanner nodecert/ /src/nodecert/
COPY --chown=scanner:scanner nodehost/ /src/nodehost/
COPY --chown=scanner:scanner nodes/ /src/nodes/
COPY --chown=scanner:scanner nodewebsite/ /src/nodewebsite/
COPY --chown=scanner:scanner service/ /src/service/
COPY --chown=scanner:scanner sub/ /src/sub/
COPY --chown=scanner:scanner third_party/ /src/third_party/
COPY --chown=scanner:scanner util/ /src/util/
COPY --chown=scanner:scanner web/ /src/web/
COPY --chown=scanner:scanner windows/ /src/windows/
USER scanner
ENV HOME=/home/scanner
ARG FRONTEND_REF=aadcfa2922cf39d130ce290a5f5bb71d0fd64edf
RUN git init frontend \
    && git -C frontend remote add origin https://github.com/serbo26-lab/s-ui-frontend-node.git \
    && git -C frontend fetch --depth 1 origin "$FRONTEND_REF" \
    && git -C frontend checkout --detach FETCH_HEAD \
    && test "$(git -C frontend rev-parse HEAD)" = "$FRONTEND_REF"
RUN cd frontend && npm ci --ignore-scripts && npm run build \
    && mkdir -p ../web/html && rm -rf ../web/html/* && cp -R dist/* ../web/html/
RUN go mod download
RUN . ./build-tags.sh \
    && go build -tags "$(tags_for test)" -ldflags "-checklinkname=0" -o sui main.go
# The scanner preserves test output even when preparation encounters a failure.
RUN . ./build-tags.sh \
    && (go test -tags "$(tags_for test)" -count=1 ./... || echo "WARNING: go test reported failures")
RUN cd frontend && (npm test || echo "WARNING: frontend tests reported failures")
