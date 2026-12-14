FROM golang:1.27.5-alpine AS build
WORKDIR /src
RUN apk add --no-cache ca-certificates
COPY go.mod go.sum ./
RUN go mod download && go mod verify
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/server ./cmd/server \
 && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/worker ./cmd/worker \
 && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/egress-gateway ./cmd/egress-gateway \
 && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/runner ./cmd/runner \
 && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/probe ./cmd/probe \
 && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/migrate ./cmd/migrate \
 && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/rotate-keys ./cmd/rotate-keys \
 && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/bootstrap-admin ./cmd/bootstrap-admin \
 && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/verify-backup ./cmd/verify-backup \
 && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/export-keyring ./cmd/export-keyring \
 && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/ingress-proxy ./cmd/ingress-proxy

FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /app
COPY --from=build /out/ /app/
COPY migrations/ /app/migrations/
USER nonroot:nonroot
EXPOSE 8080 8443
ENTRYPOINT ["/app/server"]
