FROM golang:1.25-alpine AS build
WORKDIR /src
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /pipelinelens .
FROM scratch
COPY --from=build /pipelinelens /pipelinelens
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/pipelinelens"]
