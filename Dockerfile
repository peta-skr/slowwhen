FROM golang:1.27-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY main.go ./
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o /slowwhen .

FROM alpine:3.22
COPY --from=build /slowwhen /usr/local/bin/slowwhen
ENTRYPOINT ["slowwhen"]
