# inkscale with upscayl-bin, the Real-ESRGAN models, libjxl and Vulkan drivers:
#   docker build -f docker/build/Dockerfile .
# linux/amd64 only: upscayl-bin publishes no linux/arm64 build.

## Build inkscale (static)
FROM golang:1.24-alpine AS build

WORKDIR /app
RUN apk add make git
COPY go.mod go.sum Makefile ./
RUN make deps
COPY . .
ARG VERSION
RUN make build VERSION=${VERSION}

## Fetch upscayl-bin and the models (pinned by checksum)
FROM alpine:3.23 AS fetch

ARG UPSCAYL=20251207-174704
ARG UPSCAYL_SHA256=a9fab3c770b62f2b7a35d8d6d61eb4e8b3aef79128b665c919d080b85a2292f2
ARG ESRGAN=realesrgan-ncnn-vulkan-20220424-ubuntu
ARG ESRGAN_SHA256=e5aa6eb131234b87c0c51f82b89390f5e3e642b7b70f2b9bbe95b6a285a40c96
WORKDIR /fetch
RUN apk add --no-cache curl unzip \
 && curl -fsSLo upscayl.zip "https://github.com/upscayl/upscayl-ncnn/releases/download/${UPSCAYL}/upscayl-bin-${UPSCAYL}-linux.zip" \
 && echo "${UPSCAYL_SHA256}  upscayl.zip" | sha256sum -c - \
 && curl -fsSLo esrgan.zip "https://github.com/xinntao/Real-ESRGAN/releases/download/v0.2.5.0/${ESRGAN}.zip" \
 && echo "${ESRGAN_SHA256}  esrgan.zip" | sha256sum -c - \
 && mkdir -p /opt/inkscale \
 && unzip -j upscayl.zip "*/upscayl-bin" "*/LICENSE" -d /opt/inkscale \
 && mv /opt/inkscale/LICENSE /opt/inkscale/upscayl-bin.LICENSE \
 && unzip esrgan.zip "models/*" -d /opt/inkscale \
 && chmod +x /opt/inkscale/upscayl-bin

## Runtime: glibc (upscayl-bin is dynamically linked) + Vulkan loader and Mesa drivers.
# GPUs: AMD/Intel via --device /dev/dri (Mesa radv/anv); NVIDIA via --gpus all
# (the NVIDIA Container Toolkit mounts its Vulkan driver); otherwise Mesa's
# lavapipe runs on the CPU, much slower.
FROM debian:trixie-slim

RUN apt-get update \
 && apt-get install -y --no-install-recommends libvulkan1 mesa-vulkan-drivers libgomp1 libjxl-tools \
 && rm -rf /var/lib/apt/lists/*
COPY --from=fetch /opt/inkscale /opt/inkscale
COPY --from=build /app/bin/inkscale /usr/local/bin/inkscale
# models/ is found beside the real binary, so no config is needed.
RUN ln -s /opt/inkscale/upscayl-bin /usr/local/bin/upscayl-bin

ENV NVIDIA_VISIBLE_DEVICES=all \
    NVIDIA_DRIVER_CAPABILITIES=compute,utility,graphics \
    XDG_CONFIG_HOME=/config
WORKDIR /data
VOLUME ["/config", "/data"]
ENTRYPOINT ["inkscale"]
