package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/pflag"
)

const installReceiptName = ".findo-install"

var updateRepositoryPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
var updateVersionPattern = regexp.MustCompile(`^v?([0-9]+)\.([0-9]+)\.([0-9]+)(-[0-9A-Za-z]+(?:[.-][0-9A-Za-z]+)*)?$`)

type installChannel struct {
	kind, repository, executable string
}

// A receipt is tied to the installed bytes. Replacing a curl installation with
// a source build or a manually copied binary must not authorize self-updating.
func detectInstallChannel(executable string) (installChannel, error) {
	resolved, err := filepath.EvalSymlinks(executable)
	if err != nil {
		return installChannel{}, err
	}
	resolved, err = filepath.Abs(resolved)
	if err != nil {
		return installChannel{}, err
	}
	result := installChannel{kind: "manual", executable: resolved}
	parts := strings.Split(filepath.ToSlash(resolved), "/")
	for index := 0; index+4 < len(parts); index++ {
		if parts[index] == "Cellar" && parts[index+1] == "findo" && parts[index+3] == "bin" && parts[index+4] == "findo" && index+5 == len(parts) {
			result.kind = "brew"
			return result, nil
		}
	}
	receipt := filepath.Join(filepath.Dir(resolved), installReceiptName)
	info, err := os.Lstat(receipt)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 4096 {
		return result, nil
	}
	data, err := os.ReadFile(receipt)
	if err != nil {
		return result, nil
	}
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	if len(lines) != 4 || lines[0] != "findo-install-v1" || lines[1] != "channel=github" || !strings.HasPrefix(lines[2], "repository=") || !strings.HasPrefix(lines[3], "sha256=") {
		return result, nil
	}
	repository := strings.TrimPrefix(lines[2], "repository=")
	if !updateRepositoryPattern.MatchString(repository) || strings.Contains(repository, "..") {
		return result, nil
	}
	binary, err := os.Open(resolved)
	if err != nil {
		return result, err
	}
	defer binary.Close()
	digest := sha256.New()
	if _, err := io.Copy(digest, binary); err != nil {
		return result, err
	}
	if hex.EncodeToString(digest.Sum(nil)) != strings.TrimPrefix(lines[3], "sha256=") {
		return result, nil
	}
	result.kind, result.repository = "github", repository
	return result, nil
}

type releaseVersion struct {
	parts      [3]uint64
	prerelease bool
}

func parseUpdateVersion(value string) (releaseVersion, error) {
	var result releaseVersion
	match := updateVersionPattern.FindStringSubmatch(value)
	if match == nil {
		return result, fmt.Errorf(tr("无法识别更新版本：%s"), value)
	}
	for index := range result.parts {
		number, err := strconv.ParseUint(match[index+1], 10, 64)
		if err != nil {
			return result, fmt.Errorf(tr("无法识别更新版本：%s"), value)
		}
		result.parts[index] = number
	}
	result.prerelease = match[4] != ""
	return result, nil
}

func newerStableVersion(current, latest string) (bool, error) {
	installed, err := parseUpdateVersion(current)
	if err != nil {
		return false, err
	}
	available, err := parseUpdateVersion(latest)
	if err != nil {
		return false, err
	}
	if available.prerelease || !strings.HasPrefix(latest, "v") {
		return false, fmt.Errorf(tr("更新来源不是稳定版本：%s"), latest)
	}
	for index, number := range available.parts {
		if number != installed.parts[index] {
			return number > installed.parts[index], nil
		}
	}
	return installed.prerelease, nil
}

type selfUpdater struct {
	updated                    bool
	executable, currentVersion string
	apiBase, downloadBase      string
	client                     *http.Client
}

func runUpdate(args []string, out io.Writer) error {
	_ = setLanguage("auto")
	if err := setLanguage(languageOption(args)); err != nil {
		return err
	}
	flags := pflag.NewFlagSet("findo update", pflag.ContinueOnError)
	flags.SetOutput(out)
	var help bool
	var requestedLanguage string
	flags.BoolVarP(&help, "help", "h", false, tr("显示帮助"))
	flags.StringVar(&requestedLanguage, "lang", "auto", tr("界面语言：auto、en、zh-CN 或 zh-TW；默认跟随系统"))
	flags.Usage = func() {
		fmt.Fprintln(out, tr("用法：findo update [--lang auto|en|zh-CN|zh-TW]"))
		fmt.Fprintln(out, tr("仅 curl 安装可自动更新；Homebrew 安装会显示 brew 更新命令。"))
	}
	if err := flags.Parse(args); err != nil {
		return err
	}
	if help {
		flags.Usage()
		return nil
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("%s", tr("findo update 不接受目录或其他位置参数"))
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	updater := selfUpdater{
		executable: executable, currentVersion: version,
		apiBase: "https://api.github.com", downloadBase: "https://github.com",
		client: &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(request *http.Request, via []*http.Request) error {
			if len(via) >= 10 || request.URL.Scheme != "https" {
				return fmt.Errorf("%s", tr("更新下载重定向无效"))
			}
			return nil
		}},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	if err := updater.update(ctx, out); err != nil {
		return err
	}
	if updater.updated {
		// The new installer already prepared official rules.
		return nil
	}
	fmt.Fprintln(out, tr("正在更新官方规则…"))
	store, err := newRulePackStore()
	if err != nil {
		return err
	}
	return store.runCommand(ctx, []string{"update", "official", "--lang", language()}, out)
}

func (updater selfUpdater) download(ctx context.Context, url string, limit int64) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("User-Agent", "findo/"+updater.currentVersion)
	response, err := updater.client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf(tr("检查或下载更新失败：HTTP %d"), response.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%s", tr("更新响应超过大小限制"))
	}
	return data, nil
}

func installerChecksum(manifest []byte) (string, error) {
	checksum := ""
	for _, line := range strings.Split(string(manifest), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 || fields[1] != "install.sh" {
			continue
		}
		decoded, err := hex.DecodeString(fields[0])
		if checksum != "" || err != nil || len(decoded) != sha256.Size {
			return "", fmt.Errorf("%s", tr("安装脚本的 SHA-256 校验值无效或重复"))
		}
		checksum = strings.ToLower(fields[0])
	}
	if checksum == "" {
		return "", fmt.Errorf("%s", tr("安装脚本缺少 SHA-256 校验值"))
	}
	return checksum, nil
}

func (updater *selfUpdater) update(ctx context.Context, out io.Writer) error {
	channel, err := detectInstallChannel(updater.executable)
	if err != nil {
		return err
	}
	switch channel.kind {
	case "brew":
		fmt.Fprintln(out, tr("检测到 Homebrew 安装，请运行："))
		fmt.Fprintln(out, "  brew update && brew upgrade ygcaicn/findo/findo")
		return nil
	case "manual":
		fmt.Fprintln(out, tr("当前为源码、手动安装或缺少有效安装记录，未执行自动更新。"))
		fmt.Fprintln(out, tr("源码安装请在源码目录更新代码后运行 make install；使用 curl 安装时请重新运行官方安装器。"))
		fmt.Fprintln(out, "  curl -fsSL https://github.com/ygcaicn/findo/releases/latest/download/install.sh | sh")
		return nil
	}
	fmt.Fprintln(out, tr("检测到 curl 安装，正在检查 GitHub 稳定版本…"))
	data, err := updater.download(ctx, updater.apiBase+"/repos/"+channel.repository+"/releases/latest", 1<<20)
	if err != nil {
		return err
	}
	var release struct {
		TagName    string `json:"tag_name"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
	}
	if err := json.Unmarshal(data, &release); err != nil {
		return err
	}
	if release.Draft || release.Prerelease {
		return fmt.Errorf(tr("更新来源不是稳定版本：%s"), release.TagName)
	}
	newer, err := newerStableVersion(updater.currentVersion, release.TagName)
	if err != nil {
		return err
	}
	if !newer {
		fmt.Fprintf(out, tr("当前 findo %s 已是最新稳定版或更新的版本。\n"), updater.currentVersion)
		return nil
	}
	root := updater.downloadBase + "/" + channel.repository + "/releases/download/" + release.TagName
	manifest, err := updater.download(ctx, root+"/SHA256SUMS", 1<<20)
	if err != nil {
		return err
	}
	expected, err := installerChecksum(manifest)
	if err != nil {
		return err
	}
	installer, err := updater.download(ctx, root+"/install.sh", 4<<20)
	if err != nil {
		return err
	}
	digest := sha256.Sum256(installer)
	if hex.EncodeToString(digest[:]) != expected {
		return fmt.Errorf("%s", tr("安装脚本 SHA-256 校验失败，未执行更新"))
	}
	temporary, err := os.MkdirTemp("", "findo-update-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temporary)
	path := filepath.Join(temporary, "install.sh")
	if err := os.WriteFile(path, installer, 0600); err != nil {
		return err
	}
	fmt.Fprintf(out, tr("正在更新 findo：%s → %s\n"), updater.currentVersion, strings.TrimPrefix(release.TagName, "v"))
	command := exec.CommandContext(ctx, "/bin/sh", path)
	// Remove inherited overrides so the verified receipt and resolved executable
	// determine the repository, release, and destination for this update.
	for _, value := range os.Environ() {
		if !strings.HasPrefix(value, "FINDO_VERSION=") && !strings.HasPrefix(value, "FINDO_REPOSITORY=") && !strings.HasPrefix(value, "FINDO_INSTALL_DIR=") {
			command.Env = append(command.Env, value)
		}
	}
	command.Env = append(command.Env, "FINDO_VERSION="+release.TagName, "FINDO_REPOSITORY="+channel.repository, "FINDO_INSTALL_DIR="+filepath.Dir(channel.executable))
	command.Stdout, command.Stderr = out, out
	if err := command.Run(); err != nil {
		return fmt.Errorf(tr("自动更新失败：%w"), err)
	}
	updater.updated = true
	fmt.Fprintf(out, tr("更新完成：findo %s\n"), strings.TrimPrefix(release.TagName, "v"))
	return nil
}
