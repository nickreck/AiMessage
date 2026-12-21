# Runs the Guild cloud service locally. Build from the repository root:
#
#   docker build -f deploy/cloud/Dockerfile -t guild-cloud .
#   docker run --rm -p 8080:8080 -v guild-cloud:/data guild-cloud
#
# The service speaks plain HTTP; put a TLS proxy in front of it for anything but local tests.
FROM golang:1.26 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /guild-cloud ./cmd/guild-cloud && mkdir /data

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /guild-cloud /guild-cloud
# A new volume takes this folder's owner, so the nonroot user can write the database.
COPY --from=build --chown=nonroot:nonroot /data /data
VOLUME /data
EXPOSE 8080
ENTRYPOINT ["/guild-cloud", "--addr", ":8080", "--db", "/data/guild-cloud.db"]
