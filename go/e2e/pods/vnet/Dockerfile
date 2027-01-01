# Built by "kindctl test" from the e2e directory. l8bus and l8services come from
# local checkouts, the other layer8 modules from GitHub.
FROM golang:1.27-alpine AS build
RUN apk add --no-cache git
COPY --from=l8bus go/overlay /src/l8bus/go/overlay
COPY --from=l8bus go/e2e/pods /src/l8bus/go/e2e/pods
COPY --from=l8services go/services /src/l8services/go/services
ENV CGO_ENABLED=0 GOPROXY=https://proxy.golang.org,direct GOPRIVATE=github.com/saichler
WORKDIR /src/l8services
RUN go mod init github.com/saichler/l8services && go mod edit -replace github.com/saichler/l8bus=../l8bus
WORKDIR /src/l8bus
RUN --mount=type=cache,target=/go/pkg/mod go mod init github.com/saichler/l8bus \
 && go mod edit -replace github.com/saichler/l8services=../l8services \
 && (cd ../l8services && go mod tidy) \
 && go mod tidy
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    go build -o /out/vnet ./go/e2e/pods/vnet

FROM alpine
COPY --from=build /out/vnet /usr/local/bin/vnet
ENTRYPOINT ["/usr/local/bin/vnet"]
