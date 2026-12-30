# The website in a container. Build it from the top folder of the repository:
#   docker build -f site/Dockerfile -t weftwood-site .
#   docker run --rm -p 8080:8080 weftwood-site
# Set WEFT_BASE_URL to the public address, such as https://example.com.
FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /server ./site

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /server /server
ENV PORT=8080
EXPOSE 8080
ENTRYPOINT ["/server"]
