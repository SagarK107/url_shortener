# Stage 1: compile. This image has the Go toolchain and is thrown away afterwards.
FROM golang:1.26 AS build
WORKDIR /src

# Download dependencies before copying the code. Docker caches each step, so
# this one is only repeated when go.mod or go.sum changes.
COPY go.mod go.sum ./
RUN go mod download

COPY . .

# CGO_ENABLED=0 makes a static binary that needs no C library, so it can run
# in an almost empty image. -s -w drops debug symbols to make it smaller.
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /url-shortener .

# An empty folder for the database, copied into the next stage.
RUN mkdir /data

# Stage 2: run. No shell, compiler or source code, only our binary.
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /url-shortener /url-shortener

# 65532 is this image's "nonroot" user. It must own /data to create links.db.
COPY --from=build --chown=65532:65532 /data /data

# Container defaults; the platform can override them. 0.0.0.0 is needed because
# inside a container "localhost" can't be reached from outside it.
ENV HOST=0.0.0.0 PORT=8080 DB_PATH=/data/links.db

# Documentation only: -p (or the platform) is what actually opens the port.
EXPOSE 8080

# The ["..."] form runs the binary directly, so it receives SIGTERM itself.
ENTRYPOINT ["/url-shortener"]
