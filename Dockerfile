FROM golang:1.27.1-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /washhome-api ./cmd/api

# No shell, runs as a non-root user. Includes the CA certificates for Stripe,
# Google and S3.
FROM gcr.io/distroless/static-debian13:nonroot
ENV APP_ENV=production
COPY --from=build /washhome-api /washhome-api
EXPOSE 8080
ENTRYPOINT ["/washhome-api"]
