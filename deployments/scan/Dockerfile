# syntax=docker/dockerfile:1@sha256:572cebbc2b15e6f84c077742952674889cb63cd5e9b80abdffcbe587b6f19183
# GoCV v0.42.0 使用 OpenCV 4.12.0；仅把二进制实际需要的 OpenCV 动态库复制到较新的运行环境。
FROM docker.io/gocv/opencv@sha256:10dbf13a0b04cf5aad393b5926b236a6e46f59e99f35b6dc5305d7e158568509 AS builder
WORKDIR /build
COPY go.mod go.sum ./
RUN go mod download gocv.io/x/gocv golang.org/x/image
COPY cmd/hg_scan_vision/ ./cmd/hg_scan_vision/
COPY internal/modules/document_scan/visionwire/ ./internal/modules/document_scan/visionwire/
RUN --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=1 CGO_LDFLAGS="-Wl,-rpath-link,/usr/local/lib" \
    go build -tags scan_opencv -trimpath -o /hg-scan-vision ./cmd/hg_scan_vision \
 && mkdir /scan-libs \
 && LD_LIBRARY_PATH=/usr/local/lib ldd -r /hg-scan-vision > /scan-ldd \
 && ! grep -q 'not found' /scan-ldd \
 && awk '$1 ~ /^libopencv_.*[.]so[.]412$/ || $1 == "libtbb.so" {print $3}' /scan-ldd \
    | xargs -r cp -L -t /scan-libs

FROM debian:trixie-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0 AS runtime
# Debian APT 使用发行版密钥验证仓库签名和包摘要；构建环境可按标准 HTTP_PROXY 提供可信镜像通道。
RUN --mount=type=cache,target=/var/cache/apt,sharing=locked \
    --mount=type=cache,target=/var/lib/apt/lists,sharing=locked \
    rm -f /etc/apt/apt.conf.d/docker-clean \
 && apt-get -o Acquire::Retries=3 -o APT::Update::Error-Mode=any update \
 && apt-get -o Acquire::Retries=3 install -y --no-install-recommends libstdc++6 poppler-utils poppler-data \
    libheif-examples tesseract-ocr tesseract-ocr-eng tesseract-ocr-chi-sim fonts-noto-cjk
COPY --from=builder /scan-libs/ /usr/local/lib/
COPY --from=builder /hg-scan-vision /usr/local/bin/hg-scan-vision
COPY --from=builder /usr/local/share/licenses/opencv4/ /usr/share/doc/hg-scan-vision/opencv/
COPY --from=builder /go/pkg/mod/gocv.io/x/gocv@v0.42.0/LICENSE.txt /usr/share/doc/hg-scan-vision/GoCV-LICENSE
ENV HOME=/tmp TMPDIR=/tmp OPENCV_IO_MAX_IMAGE_PIXELS=40000000 OPENCV_IO_MAX_IMAGE_WIDTH=16000 OPENCV_IO_MAX_IMAGE_HEIGHT=16000 OMP_THREAD_LIMIT=1
RUN ldconfig && LD_BIND_NOW=1 hg-scan-vision probe
USER 65532:65532
ENTRYPOINT ["/usr/bin/timeout", "--signal=KILL", "370s", "/usr/local/bin/hg-scan-vision"]
