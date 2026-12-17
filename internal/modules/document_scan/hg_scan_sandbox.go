package documentscan

import (
	wire "MLC_GO/internal/modules/document_scan/visionwire"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

var hgScanImageDigest = regexp.MustCompile(`^(?:[a-z0-9._:/-]+@)?sha256:[a-f0-9]{64}$`)

// HGScanSandbox 是可信调度器所需的隔离执行边界；两个路径均由调度器创建。
type HGScanSandbox interface {
	HGProbe(ctx context.Context) (wire.HGCapabilities, error)
	HGRun(ctx context.Context, inputDir, outputDir string) error
}

type hgScanDocker struct {
	binary string // 可信宿主机路径中的 Docker 客户端。
	socket string // 显式本地 Unix Socket，禁止远端 Docker 主机。
	image  string // 只接受固定镜像摘要，容器执行期间不拉取镜像。
	user   string // 宿主执行账号 UID:GID，用于读取只读卷与写入结果卷。
}

// HGNewScanDockerSandbox 构造隔离执行器；只在可信调度器进程使用，不给 HTTP 服务挂 Docker Socket。
func HGNewScanDockerSandbox(socket, image string) (HGScanSandbox, error) {
	if !filepath.IsAbs(socket) || strings.ContainsAny(socket, "?#\n\r") || !hgScanImageDigest.MatchString(image) || os.Geteuid() <= 0 {
		return nil, errors.New("扫描调度器须以非 root 服务账号运行，使用本地 Docker Socket 和固定镜像摘要")
	}
	binary, err := exec.LookPath("docker")
	if err != nil || !filepath.IsAbs(binary) {
		return nil, errors.New("扫描隔离运行时未找到可信 Docker 客户端")
	}
	return &hgScanDocker{binary: binary, socket: socket, image: image, user: strconv.Itoa(os.Geteuid()) + ":" + strconv.Itoa(os.Getegid())}, nil
}

type hgScanLogLimit struct {
	buf      bytes.Buffer // 仅在 probe 时解析的运行时能力 JSON。
	overflow bool         // 输出超过最大 JSON 预算时失败关闭。
}

type hgScanOutputLimit struct {
	writer    io.Writer // 调度器打开的常规文件，容器进程无法接触宿主输出目录。
	remaining int64     // 可写入磁盘的剩余字节。
	overflow  bool      // 标记截断；结果失败时不能误当成有效文档。
}

func (w *hgScanOutputLimit) Write(data []byte) (int, error) {
	if int64(len(data)) > w.remaining {
		w.overflow = true
		return 0, errors.New("隔离引擎输出超过限制")
	}
	written, err := w.writer.Write(data)
	w.remaining -= int64(written)
	return written, err
}

func (b *hgScanLogLimit) Write(data []byte) (int, error) {
	room := (16 << 10) - b.buf.Len()
	if len(data) > room {
		b.overflow = true
	}
	if room > 0 {
		_, _ = b.buf.Write(data[:min(room, len(data))])
	}
	return len(data), nil
}

func (r *hgScanDocker) HGProbe(ctx context.Context) (wire.HGCapabilities, error) {
	out := &hgScanLogLimit{}
	if err := r.hgRun(ctx, nil, "probe", out); err != nil {
		return wire.HGCapabilities{}, err
	}
	var caps wire.HGCapabilities
	if out.overflow || json.Unmarshal(out.buf.Bytes(), &caps) != nil || caps.Pipeline != wire.HGPipeline ||
		caps.OpenCV != wire.HGOpenCVVersion || len(caps.MIMEs) == 0 {
		return wire.HGCapabilities{}, errors.New("扫描引擎自检未返回兼容的能力声明")
	}
	return caps, nil
}

func (r *hgScanDocker) HGRun(ctx context.Context, inputDir, outputDir string) error {
	if !filepath.IsAbs(inputDir) || strings.ContainsAny(inputDir, ",:\r\n") {
		return errors.New("扫描临时卷路径不合法")
	}
	path := filepath.Join(outputDir, wire.HGResultFile)
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	result := hgScanOutputLimit{writer: file, remaining: wire.HGMaxResultBytes}
	err = r.hgRun(ctx, []string{
		"--mount", "type=bind,src=" + inputDir + ",dst=/scan-in,readonly",
		"--tmpfs", "/scan-out:rw,noexec,nosuid,nodev,size=160m,mode=1777",
	}, "process", &result)
	closeErr := file.Close()
	// 引擎以退出码 2 表示固定的失败回执；其余退出不得解析为业务错误。
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 2 && !result.overflow && closeErr == nil &&
		result.remaining >= wire.HGMaxResultBytes-1024 {
		_ = os.Rename(path, filepath.Join(outputDir, wire.HGFailureFile))
	}
	return errors.Join(err, closeErr)
}

func (r *hgScanDocker) hgRun(ctx context.Context, mounts []string, operation string, stdout io.Writer) error {
	name := "hg-scan-" + uuid.NewString()
	args := []string{"-H", "unix://" + r.socket, "run", "--rm", "--pull=never", "--network=none",
		"--name", name, "--read-only", "--cap-drop=ALL", "--security-opt=no-new-privileges",
		"--log-driver=none", "--init",
		"--user", r.user, "--memory=1024m", "--memory-swap=1024m", "--cpus=1.5", "--pids-limit=48",
		"--tmpfs", "/tmp:rw,noexec,nosuid,nodev,size=512m,mode=1777", "--ulimit", "fsize=157286400:157286400"}
	args = append(args, mounts...)
	args = append(args, r.image, operation)
	cmd := exec.CommandContext(ctx, r.binary, args...)
	cmd.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin", "HOME=/nonexistent", "LC_ALL=C"}
	cmd.Stdout, cmd.Stderr = stdout, io.Discard
	cmd.WaitDelay = 3 * time.Second
	err := cmd.Run()
	if err != nil {
		// 取消 docker 客户端不等于取消容器。按本次随机容器名显式回收，且不给请求延后无限等待。
		cleanup, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		remove := exec.CommandContext(cleanup, r.binary, "-H", "unix://"+r.socket, "rm", "-f", name)
		remove.Env, remove.Stdout, remove.Stderr = cmd.Env, io.Discard, io.Discard
		_ = remove.Run()
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return err
}
