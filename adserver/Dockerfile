FROM rust:1-slim-bookworm AS build
WORKDIR /src
COPY . .
RUN cargo build --release --locked --target-dir /build
RUN find /build -name adserver -type f -perm -u+x -path '*release*' -exec cp {} /adserver \;

FROM gcr.io/distroless/cc-debian12:nonroot
COPY --from=build /adserver /adserver
ENTRYPOINT ["/adserver"]
