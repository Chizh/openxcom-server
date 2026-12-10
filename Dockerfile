FROM golang:1.22-alpine AS build
WORKDIR /src
COPY go.mod ./
COPY *.go ./
RUN go vet ./... && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /openxcom-server .

FROM scratch
COPY --from=build /openxcom-server /openxcom-server
EXPOSE 7777
USER 65534:65534
ENTRYPOINT ["/openxcom-server"]
