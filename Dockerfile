FROM golang:1.27.5-bookworm AS build
WORKDIR /src
COPY go.mod ./
COPY internal ./internal
COPY cmd ./cmd
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/contractreplay ./cmd/contractreplay

FROM scratch
COPY --from=build /out/contractreplay /contractreplay
USER 65532:65532
ENV PORT=8080
EXPOSE 8080
ENTRYPOINT ["/contractreplay"]
