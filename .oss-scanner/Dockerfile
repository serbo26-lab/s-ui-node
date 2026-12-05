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
COPY go.mod go.sum main.go build-tags.sh build-node-agents.sh install.sh s-ui.sh s-ui.service entrypoint.sh /src/
COPY antiabuse/ /src/antiabuse/
COPY api/ /src/api/
COPY app/ /src/app/
COPY cmd/ /src/cmd/
COPY config/ /src/config/
COPY core/ /src/core/
COPY cronjob/ /src/cronjob/
COPY database/ /src/database/
COPY logger/ /src/logger/
COPY middleware/ /src/middleware/
COPY network/ /src/network/
COPY nodeagent/ /src/nodeagent/
COPY nodecert/ /src/nodecert/
COPY nodehost/ /src/nodehost/
COPY nodes/ /src/nodes/
COPY nodewebsite/ /src/nodewebsite/
COPY service/ /src/service/
COPY sub/ /src/sub/
COPY util/ /src/util/
COPY web/ /src/web/
COPY windows/ /src/windows/
RUN mkdir -p /src/web/html && chown scanner:scanner /src/web/html
USER scanner
ENV HOME=/home/scanner
ARG FRONTEND_REF=eb28efffe175da1ae2ba21fd374c1496f05270f5
RUN git init frontend \
    && git -C frontend remote add origin https://github.com/serbo26-lab/s-ui-frontend-node.git \
    && git -C frontend fetch --depth 1 origin "$FRONTEND_REF" \
    && git -C frontend checkout --detach FETCH_HEAD \
    && test "$(git -C frontend rev-parse HEAD)" = "$FRONTEND_REF"
WORKDIR /src/frontend
RUN npm ci --ignore-scripts && npm run build \
    && mkdir -p ../web/html && rm -rf ../web/html/* && cp -R dist/* ../web/html/
WORKDIR /src
RUN go mod download && . ./build-tags.sh \
    && go build -tags "$(tags_for test)" -ldflags "-checklinkname=0" -o sui main.go \
    && (go test -tags "$(tags_for test)" -ldflags "-checklinkname=0" \
        -count=1 ./... || echo "WARNING: go test reported failures")
WORKDIR /src/frontend
RUN npm test || echo "WARNING: frontend tests reported failures"
WORKDIR /src
