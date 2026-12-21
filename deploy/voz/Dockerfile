# Desert Ant Voz (speech to text) and Who (speaker labels) for Phon, on the
# CPU: vozworker (Swift SDK) keeps the models loaded, vozd serves an
# OpenAI-compatible endpoint like the Parakeet one. Models download into
# /cache on first use (about 400 MB, kept in a volume). See README.md.
FROM golang:1.27-alpine AS front
WORKDIR /src
COPY server/ .
RUN CGO_ENABLED=0 go build -trimpath -o /vozd .

FROM swift:6.2 AS build
# The SDK links a prebuilt Ant Kernels library from Desert Ant's release,
# pinned by the SHA-256 in desert-ant-core 7.0.2's kernels.lock.json (ADD
# --checksum refuses any other file).
WORKDIR /src
COPY Package.swift Package.resolved ./
RUN swift package resolve
ADD --checksum=sha256:c23911963eac82770808324762e895dbd69d9359cf4cdc7d8b16eda29f92aa2d \
    https://github.com/Desert-Ant-Labs/kernels/releases/download/v0.1.5/antkernels-linux-x86_64.tar.gz /tmp/k.tgz
RUN K=.build/checkouts/desert-ant-core/Vendor/antkernels/linux-x86_64 \
    && rm -rf "$K" && mkdir -p "$K" && tar -xzf /tmp/k.tgz -C "$K" \
    && echo c23911963eac82770808324762e895dbd69d9359cf4cdc7d8b16eda29f92aa2d > "$K/.sha256"
COPY Sources Sources
RUN swift build -c release --product vozworker && cp .build/release/vozworker /vozworker

FROM swift:6.2-slim
RUN apt-get update && apt-get install -y --no-install-recommends ffmpeg ca-certificates \
    && rm -rf /var/lib/apt/lists/* \
    && useradd -r -u 10002 -d /cache voz && mkdir -p /cache && chown voz /cache
COPY --from=build /vozworker /usr/local/bin/vozworker
COPY --from=front /vozd /usr/local/bin/vozd
USER voz
ENV HOME=/cache VOZ_CACHE=/cache
EXPOSE 8080
CMD ["vozd"]
