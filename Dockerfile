FROM golang:1.24-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -o /out/routerd ./cmd/routerd && \
    CGO_ENABLED=0 go build -trimpath -o /out/router-demo ./cmd/router-demo && \
    CGO_ENABLED=0 go build -trimpath -o /out/cabinet-account ./cmd/cabinet-account

FROM alpine:3.23 AS router
COPY --from=build /out/routerd /usr/local/bin/routerd
COPY --from=build /out/cabinet-account /usr/local/bin/cabinet-account
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/routerd"]

FROM alpine:3.23 AS demo
COPY --from=build /out/router-demo /usr/local/bin/router-demo
COPY examples/demo/catalog.json /examples/demo/catalog.json
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/router-demo"]

FROM build AS tests
CMD ["go", "test", "./..."]

FROM mcr.microsoft.com/playwright:v1.62.1-noble AS browser-tests
WORKDIR /tests/browser
COPY tests/browser/package.json tests/browser/package-lock.json ./
RUN npm ci --omit=dev
COPY tests/browser/*.mjs ./
CMD ["node", "smoke.mjs"]
