package browser

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

const mib = 1 << 20
const defaultMemory = 3072 * mib
const memoryFile = "memory-limit"

type MemoryStatus struct {
	Exists     bool   `json:"exists"`
	Running    bool   `json:"running"`
	LimitBytes int64  `json:"limitBytes"`
	Usage      string `json:"usage,omitempty"`
}

func ValidMemoryMiB(limit int64) bool {
	return limit >= 6 && limit <= math.MaxInt64/(2*mib)
}

func (d *Docker) savedMemory(key string) (int64, error) {
	data, err := os.ReadFile(filepath.Join(d.DataDir, "runtime", key, memoryFile))
	if os.IsNotExist(err) {
		return defaultMemory, nil
	}
	limit, parseErr := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64)
	if err != nil || parseErr != nil || !ValidMemoryMiB(limit) {
		return 0, runtimeError("memory_config_invalid", "容器内存设置读取失败")
	}
	return limit * mib, nil
}

var memoryUsagePattern = regexp.MustCompile(`^([0-9]+(?:\.[0-9]+)?)(B|KiB|MiB|GiB|TiB|PiB)$`)

func usageBytes(usage string) (float64, bool) {
	match := memoryUsagePattern.FindStringSubmatch(usage)
	if len(match) == 0 {
		return 0, false
	}
	number, err := strconv.ParseFloat(match[1], 64)
	unit := map[string]float64{"B": 1, "KiB": 1 << 10, "MiB": mib, "GiB": 1 << 30, "TiB": 1 << 40, "PiB": 1 << 50}
	return number * unit[match[2]], err == nil
}

func (d *Docker) Memory(ctx context.Context, key string, limitMiB int64) (MemoryStatus, error) {
	if !accountKey.MatchString(key) {
		return MemoryStatus{}, runtimeError("account_invalid", "账户标识无效")
	}
	if limitMiB != 0 && !ValidMemoryMiB(limitMiB) {
		return MemoryStatus{}, runtimeError("memory_invalid", "请输入至少 6 MiB 的有效整数")
	}
	lock := d.lock(key)
	lock.Lock()
	defer lock.Unlock()
	info, err := d.inspectAccount(ctx, key)
	if err != nil && !errors.Is(err, ErrNotStarted) {
		return MemoryStatus{}, err
	}
	state := MemoryStatus{Exists: err == nil, Running: info.State.Running, LimitBytes: info.HostConfig.Memory}
	if !state.Exists && limitMiB == 0 {
		state.LimitBytes, err = d.savedMemory(key)
		return state, err
	}
	if state.Running {
		if data, statsErr := d.run(ctx, "stats", "--no-stream", "--format", "{{.MemUsage}}", info.ID); statsErr == nil {
			usage, _, _ := strings.Cut(string(data), "/")
			usage = strings.TrimSpace(usage)
			if _, ok := usageBytes(usage); ok {
				state.Usage = usage
			}
		}
	}
	if limitMiB == 0 {
		return state, nil
	}
	limit := limitMiB * mib
	if state.Running && (state.LimitBytes == 0 || limit < state.LimitBytes) {
		used, ok := usageBytes(state.Usage)
		if !ok || used >= float64(limit) {
			return state, runtimeError("memory_in_use", "请先释放内存，再调低上限。新上限必须高于当前占用")
		}
	}
	dir := filepath.Join(d.DataDir, "runtime", key)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return state, runtimeError("memory_config_failed", "无法保存容器内存设置")
	}
	pending, err := os.CreateTemp(dir, ".memory-limit-*")
	if err != nil {
		return state, runtimeError("memory_config_failed", "无法保存容器内存设置")
	}
	defer os.Remove(pending.Name())
	_, err = pending.WriteString(strconv.FormatInt(limitMiB, 10))
	closeErr := pending.Close()
	if err != nil || closeErr != nil {
		return state, runtimeError("memory_config_failed", "无法保存容器内存设置")
	}
	if state.Exists && state.LimitBytes != limit {
		args := []string{"update", "--memory", strconv.FormatInt(limit, 10)}
		if swap := info.HostConfig.MemorySwap; swap > 0 {
			extra := max(0, swap-info.HostConfig.Memory)
			if extra > math.MaxInt64-limit {
				return state, runtimeError("memory_invalid", "内存上限超出 Docker 可配置范围")
			}
			args = append(args, "--memory-swap", strconv.FormatInt(limit+extra, 10))
		}
		if _, err = d.run(ctx, append(args, info.ID)...); err != nil {
			return state, runtimeError("memory_update_failed", "Docker 拒绝调整内存上限，请检查容器和宿主机资源")
		}
	}
	if err = os.Rename(pending.Name(), filepath.Join(dir, memoryFile)); err != nil {
		return state, runtimeError("memory_config_failed", "内存设置未持久化，请检查数据目录后重试")
	}
	state.LimitBytes = limit
	return state, nil
}
