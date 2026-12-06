FROM golang:1.26.11-alpine3.23@sha256:23f198931d4bd83b4f5a613bd75656257ae8bf832dcbc2db80e1050b5219ca2a AS build
WORKDIR /work
ENV CGO_ENABLED=0 GOTOOLCHAIN=local GOWORK=off
COPY go.mod ./
COPY src/ ./src/
COPY tests/ ./tests/
COPY examples/ ./examples/
RUN --network=none go test ./... \
 && go build -trimpath -buildvcs=false -ldflags="-s -w -buildid=" -o /out/ ./src/cmd/bondquote ./src/cmd/bondbench

FROM scratch AS benchmark
COPY --from=build /out/bondbench /bondbench
USER 65532:65532
ENTRYPOINT ["/bondbench"]

FROM scratch AS app
COPY --from=build /out/bondquote /bondquote
COPY --from=build /work/examples/portfolio.json /portfolio.json
USER 65532:65532
ENTRYPOINT ["/bondquote"]
CMD ["-in", "/portfolio.json", "-format", "table"]
