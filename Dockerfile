# Multi-stage build: compile a static binary, ship it on a minimal base.
FROM golang:1.23-alpine AS build

WORKDIR /src
COPY go.mod ./
RUN go mod download

COPY . .

ARG VERSION=dev
ARG COMMIT=none
RUN CGO_ENABLED=0 go build -trimpath \
        -ldflags "-s -w -X main.version=${VERSION} -X main.commit=${COMMIT}" \
        -o /out/ringd ./cmd/ringd && \
    CGO_ENABLED=0 go build -trimpath \
        -ldflags "-s -w -X main.version=${VERSION}" \
        -o /out/ringctl ./cmd/ringctl

FROM gcr.io/distroless/static-debian12:nonroot

COPY --from=build /out/ringd /ringd
COPY --from=build /out/ringctl /ringctl

EXPOSE 8080
USER nonroot:nonroot
ENTRYPOINT ["/ringd"]
