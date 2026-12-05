package agentwire

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/linguo2625469/workbuddy2api-panel/internal/logx"
	"github.com/linguo2625469/workbuddy2api-panel/internal/safefile"
)

// 本文件是编排层：把「选模型 → 生成新内容 → 预览 / 写入 / 还原」串起来。
// 落盘统一走 safefile.Write（tmp + fsync + rename）；旧内容另存带时间戳的备份，供还原。
// 与账号凭证的写入路径同一套掉电安全保证。

// Plan 是一次接线前的预览结果。
type Plan struct {
	AgentID   string       `json:"agent"`
	AgentName string       `json:"agent_name"`
	Installed bool         `json:"installed"`
	Files     []FileChange `json:"files"`
}

// FileChange 是单个文件的改动预览。
type FileChange struct {
	Path    string `json:"path"`
	Exists  bool   `json:"exists"`
	Changed bool   `json:"changed"`
	Before  string `json:"before"`
	After   string `json:"after"`
}

// Plan 生成但不落盘，供前端展示 diff。
func BuildPlan(agentID string, in Input) (*Plan, error) {
	a, ok := Lookup(agentID)
	if !ok {
		return nil, fmt.Errorf("未知的 agent：%s", agentID)
	}
	if err := in.validate(); err != nil {
		return nil, err
	}
	home := userHome()
	if home == "" {
		return nil, errors.New("无法定位用户主目录")
	}
	rendered, err := a.Render(home, in)
	if err != nil {
		return nil, err
	}
	p := &Plan{AgentID: a.ID, AgentName: a.Name, Installed: a.Detect(home)}
	for _, path := range sortedPaths(rendered) {
		after := rendered[path]
		before, err := os.ReadFile(path)
		exists := err == nil
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		p.Files = append(p.Files, FileChange{
			Path: path, Exists: exists,
			Changed: string(before) != after,
			Before:  string(before), After: after,
		})
	}
	return p, nil
}

// Apply 生成并落盘，返回实际改动结果。
// 已存在的文件先留带时间戳备份再原子替换；新建的文件用 0600（含密钥）。
func Apply(agentID string, in Input) (*Plan, error) {
	plan, err := BuildPlan(agentID, in)
	if err != nil {
		return nil, err
	}
	for i := range plan.Files {
		f := &plan.Files[i]
		if !f.Changed {
			continue
		}
		perm := os.FileMode(0o600)
		if st, err := os.Stat(f.Path); err == nil {
			perm = st.Mode().Perm()
		}
		if err := os.MkdirAll(filepath.Dir(f.Path), 0o700); err != nil {
			return nil, fmt.Errorf("创建目录 %s 失败：%w", filepath.Dir(f.Path), err)
		}
		if f.Exists {
			// 带时间戳的备份是可还原性的唯一依据（还原接口按它定位）。
			// 不用 safefile.WriteKeep：它假定内容是 JSON，TOML 会被判为损坏
			// 而另存成 .bad-<时间>，.bak 里反而是更早的内容。
			if err := backupCopy(f.Path); err != nil {
				return nil, err
			}
			if err := safefile.Write(f.Path, []byte(f.After), perm); err != nil {
				return nil, fmt.Errorf("写入 %s 失败：%w", f.Path, err)
			}
		} else {
			if err := safefile.Write(f.Path, []byte(f.After), perm); err != nil {
				return nil, fmt.Errorf("写入 %s 失败：%w", f.Path, err)
			}
		}
		logx.Infof("agentwire: 已写入 %s（agent=%s）", f.Path, agentID)
	}
	return plan, nil
}

// backupCopy 留一份 <path>.wb2api-<时间戳>.bak，供还原。
func backupCopy(path string) error {
	prev, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	dst := path + ".wb2api-" + time.Now().Format("20060102-150405") + ".bak"
	return safefile.Write(dst, prev, 0o600)
}

// Backups 列出某 agent 的可还原备份（按时间倒序）。
type Backup struct {
	Path string    `json:"path"`
	At   time.Time `json:"at"`
	Size int64     `json:"size"`
}

// ListBackups 列出 agent 目标文件旁带 .wb2api- 时间戳的备份。
func ListBackups(agentID string) ([]Backup, error) {
	a, ok := Lookup(agentID)
	if !ok {
		return nil, fmt.Errorf("未知的 agent：%s", agentID)
	}
	home := userHome()
	if home == "" {
		return nil, errors.New("无法定位用户主目录")
	}
	var out []Backup
	for _, rel := range a.Files {
		path := filepath.Join(home, filepath.FromSlash(rel))
		dir := filepath.Dir(path)
		base := filepath.Base(path)
		ents, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range ents {
			name := e.Name()
			if !strings.HasPrefix(name, base+".wb2api-") || !strings.HasSuffix(name, ".bak") {
				continue
			}
			st, err := e.Info()
			if err != nil {
				continue
			}
			out = append(out, Backup{
				Path: filepath.Join(dir, name),
				At:   st.ModTime(),
				Size: st.Size(),
			})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At.After(out[j].At) })
	if out == nil {
		out = []Backup{}
	}
	return out, nil
}

// Restore 用指定备份覆盖回目标文件（先给当前内容也留一份备份，可反悔）。
func Restore(agentID, backupPath string) error {
	a, ok := Lookup(agentID)
	if !ok {
		return fmt.Errorf("未知的 agent：%s", agentID)
	}
	home := userHome()
	if home == "" {
		return errors.New("无法定位用户主目录")
	}
	// 只允许还原该 agent 自己的备份文件：拒绝任意外部路径。
	target, ok := restoreTarget(a, home, backupPath)
	if !ok {
		return errors.New("备份路径不属于该 agent")
	}
	data, err := os.ReadFile(backupPath)
	if err != nil {
		return fmt.Errorf("读取备份失败：%w", err)
	}
	if err := backupCopy(target); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	perm := os.FileMode(0o600)
	if st, err := os.Stat(target); err == nil {
		perm = st.Mode().Perm()
	}
	if err := safefile.Write(target, data, perm); err != nil {
		return fmt.Errorf("还原 %s 失败：%w", target, err)
	}
	logx.Infof("agentwire: 已从 %s 还原 %s", backupPath, target)
	return nil
}

// restoreTarget 校验 backupPath 是 agent 候选文件的同目录 .wb2api- 备份，返回目标文件。
func restoreTarget(a Agent, home, backupPath string) (string, bool) {
	abs, err := filepath.Abs(backupPath)
	if err != nil {
		return "", false
	}
	for _, rel := range a.Files {
		target := filepath.Join(home, filepath.FromSlash(rel))
		if filepath.Dir(abs) != filepath.Dir(target) {
			continue
		}
		base := filepath.Base(target)
		name := filepath.Base(abs)
		if strings.HasPrefix(name, base+".wb2api-") && strings.HasSuffix(name, ".bak") {
			return target, true
		}
	}
	return "", false
}

// Status 是各 agent 的安装与当前接线状态。
type Status struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Installed bool     `json:"installed"`
	Files     []string `json:"files"`
	Backups   int      `json:"backups"`
}

// Statuses 返回全部 agent 的状态（供前端渲染按钮与降级提示）。
func Statuses() []Status {
	home := userHome()
	out := make([]Status, 0, 5)
	for _, a := range Agents() {
		st := Status{ID: a.ID, Name: a.Name, Files: []string{}}
		for _, rel := range a.Files {
			st.Files = append(st.Files, filepath.Join(home, filepath.FromSlash(rel)))
		}
		if home != "" {
			st.Installed = a.Detect(home)
			if bs, err := ListBackups(a.ID); err == nil {
				st.Backups = len(bs)
			}
		}
		out = append(out, st)
	}
	return out
}

func sortedPaths(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
