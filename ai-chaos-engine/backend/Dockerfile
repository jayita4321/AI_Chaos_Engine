FROM golang:1.22-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /chaos .

FROM alpine:3.20
COPY --from=build /chaos /chaos
EXPOSE 8080 8081
ENTRYPOINT ["/chaos"]
