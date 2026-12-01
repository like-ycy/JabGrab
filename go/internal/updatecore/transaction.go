package updatecore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

type operation struct {
	Target, New, Backup string
	HadOld              bool
}
type transaction struct {
	Dir        string
	PID        int
	App        string
	AppBinary  string
	Ops        []operation
	OldRecords map[string]receipt
	Records    map[string]receipt
	Phase      string
}

func (s *Service) Apply(ids []string) error {
	if len(ids) == 0 {
		return errors.New("请选择已下载的更新")
	}
	s.mu.Lock()
	if s.busy {
		s.mu.Unlock()
		return errors.New("已有更新操作正在进行")
	}
	plans := []prepared{}
	seen := map[string]bool{}
	for _, id := range ids {
		p, ok := s.plans[id]
		if !ok {
			s.mu.Unlock()
			return fmt.Errorf("%s 尚未准备完成", id)
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		plans = append(plans, p)
	}
	s.busy = true
	s.lastError = ""
	s.mu.Unlock()
	go s.applyPrepared(plans)
	return nil
}
func (s *Service) applyPrepared(plans []prepared) {
	if err := s.validatePlan(plans); err != nil {
		s.fail(plans[0].ID, err)
		s.mu.Lock()
		s.busy = false
		s.mu.Unlock()
		return
	}
	ids := []string{}
	for _, p := range plans {
		ids = append(ids, p.ID)
	}
	ctx, cancel := context.WithTimeout(s.life, 30*time.Minute)
	defer cancel()
	s.mu.Lock()
	s.cancel = cancel
	s.mu.Unlock()
	defer func() { s.mu.Lock(); s.busy = false; s.applying = false; s.cancel = nil; s.mu.Unlock() }()
	release := func() {}
	for s.opts.Reserve != nil {
		fn, err := s.opts.Reserve(ids)
		if err == nil {
			release = fn
			break
		}
		for _, id := range ids {
			s.set(id, "waiting", err.Error())
		}
		select {
		case <-ctx.Done():
			for _, id := range ids {
				s.set(id, "ready", "已取消等待，更新包已保留")
			}
			return
		case <-time.After(time.Second):
		}
	}
	defer release()
	s.mu.Lock()
	s.applying = true
	s.mu.Unlock()
	if err := os.MkdirAll(s.opts.DataDir, 0700); err != nil {
		s.fail(ids[0], err)
		return
	}
	lock, err := lockFile(filepath.Join(s.opts.DataDir, "install.lock"))
	if err != nil {
		s.fail(ids[0], errors.New("另一个实例正在更新"))
		return
	}
	defer lock.Close()
	if _, err := os.Stat(filepath.Join(s.opts.DataDir, "transaction.json")); err == nil {
		s.fail(ids[0], errors.New("上次更新尚未完成，请重启应用恢复"))
		return
	}
	t := transaction{Dir: s.opts.DataDir, PID: os.Getpid(), OldRecords: map[string]receipt{}, Records: map[string]receipt{}, Phase: "prepared"}
	s.mu.Lock()
	for k, v := range s.records {
		t.OldRecords[k] = v
		t.Records[k] = v
	}
	s.mu.Unlock()
	appVersion := s.opts.Version
	for _, p := range plans {
		if p.ID == "app" {
			appVersion = p.Release.Version
		}
	}
	for _, p := range plans {
		d, _ := s.def(p.ID)
		if !compatible(p.Release, appVersion, d.Protocol) {
			s.fail(p.ID, errors.New("所选更新之间的协议不兼容"))
			return
		}
		current := s.local(p.ID)
		if current.Path != "" && current.Version == "" {
			current.Version, _ = probeVersion(current.Path, d.VersionArgs)
		}
		if current.Path != p.Original.Path || current.Version != p.Original.Version {
			s.fail(p.ID, errors.New("程序路径或版本已改变，请重新下载更新"))
			return
		}
		root := filepath.Join(p.Stage, filepath.FromSlash(p.Asset.Root))
		backup := p.Target + ".update-backup"
		if _, err := os.Lstat(backup); err == nil {
			s.fail(p.ID, fmt.Errorf("存在上次更新备份，请先恢复或移走：%s", backup))
			return
		}
		_, statErr := os.Lstat(p.Target)
		if statErr != nil && !os.IsNotExist(statErr) {
			s.fail(p.ID, statErr)
			return
		}
		t.Ops = append(t.Ops, operation{Target: p.Target, New: root, Backup: backup, HadOld: statErr == nil})
		if p.ID == "app" {
			t.App = p.Target
			rel, _ := filepath.Rel(root, p.Binary)
			t.AppBinary = filepath.Join(p.Target, rel)
		} else {
			rel, err := filepath.Rel(root, p.Binary)
			if err != nil {
				s.fail(p.ID, err)
				return
			}
			t.Records[p.ID] = receipt{ID: p.ID, Project: s.opts.Project, Version: p.Release.Version, Revision: p.Release.Revision, SHA256: p.Asset.SHA256, Path: filepath.Join(p.Target, rel)}
		}
	}
	if err := atomicJSON(filepath.Join(t.Dir, "transaction.json"), t); err != nil {
		s.fail(ids[0], err)
		return
	}
	if t.App != "" {
		// The helper copy lives outside the install target and survives its replacement.
		exe, err := os.Executable()
		if err != nil {
			s.fail("app", err)
			return
		}
		helper := filepath.Join(t.Dir, executableName("update-helper"))
		if err = copyFile(exe, helper); err != nil {
			s.fail("app", err)
			return
		}
		cmd := exec.Command(helper, "--apply-update", filepath.Join(t.Dir, "transaction.json"))
		hide(cmd)
		// Release before helper attempts to lock. The persisted transaction blocks a second update.
		lock.Close()
		if err = cmd.Start(); err != nil {
			os.Remove(filepath.Join(t.Dir, "transaction.json"))
			s.fail("app", err)
			return
		}
		_ = cmd.Process.Release()
		s.set("app", "restarting", "正在退出并替换程序")
		if s.opts.Quit != nil {
			s.opts.Quit()
		}
		return
	}
	err = execute(&t)
	if err == nil {
		for _, p := range plans {
			r := t.Records[p.ID]
			d, _ := s.def(p.ID)
			var v string
			v, err = probeVersion(r.Path, d.VersionArgs)
			if err != nil || Compare(v, p.Release.Version) != 0 {
				if err == nil {
					err = errors.New("更新后版本验证失败")
				}
				break
			}
		}
	}
	if err == nil {
		s.mu.Lock()
		s.records = t.Records
		s.mu.Unlock()
		if s.opts.Changed != nil {
			for _, p := range plans {
				if err = s.opts.Changed(p.ID, t.Records[p.ID].Path); err != nil {
					break
				}
			}
		}
	}
	if err != nil {
		restoreErr := rollback(&t)
		s.mu.Lock()
		s.records = t.OldRecords
		s.mu.Unlock()
		if restoreErr != nil {
			err = fmt.Errorf("%v；恢复失败：%w", err, restoreErr)
		}
		for _, id := range ids {
			s.fail(id, err)
		}
		return
	}
	if err = finish(&t); err != nil {
		s.fail(ids[0], err)
		return
	}
	s.mu.Lock()
	for _, p := range plans {
		delete(s.plans, p.ID)
	}
	s.mu.Unlock()
	for _, p := range plans {
		os.RemoveAll(p.Stage)
		s.set(p.ID, "installed", "已更新并验证")
		s.refreshLocal()
	}
}
func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0700)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	ce := out.Close()
	if err != nil {
		return err
	}
	return ce
}
func execute(t *transaction) error {
	t.Phase = "applying"
	if err := atomicJSON(filepath.Join(t.Dir, "transaction.json"), t); err != nil {
		return err
	}
	for _, op := range t.Ops {
		if op.HadOld {
			if err := retryRename(op.Target, op.Backup); err != nil {
				return err
			}
		}
		if err := retryRename(op.New, op.Target); err != nil {
			return err
		}
	}
	return atomicJSON(filepath.Join(t.Dir, "installed.json"), t.Records)
}
func retryRename(from, to string) error {
	var err error
	for i := 0; i < 30; i++ {
		if err = os.Rename(from, to); err == nil {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return err
}
func rollback(t *transaction) error {
	for i := len(t.Ops) - 1; i >= 0; i-- {
		op := t.Ops[i]
		if _, err := os.Stat(op.Backup); err == nil {
			if err = os.RemoveAll(op.Target); err != nil {
				return err
			}
			if err = retryRename(op.Backup, op.Target); err != nil {
				return err
			}
		} else if !op.HadOld {
			if _, err := os.Stat(op.New); os.IsNotExist(err) {
				if err = os.RemoveAll(op.Target); err != nil {
					return err
				}
			}
		}
	}
	if err := atomicJSON(filepath.Join(t.Dir, "installed.json"), t.OldRecords); err != nil {
		return err
	}
	_ = atomicJSON(filepath.Join(t.Dir, "result.json"), "上次更新失败，已恢复旧版")
	return os.Remove(filepath.Join(t.Dir, "transaction.json"))
}
func finish(t *transaction) error {
	t.Phase = "committed"
	if err := atomicJSON(filepath.Join(t.Dir, "transaction.json"), t); err != nil {
		return err
	}
	for _, op := range t.Ops {
		if err := os.RemoveAll(op.Backup); err != nil {
			return err
		}
	}
	_ = atomicJSON(filepath.Join(t.Dir, "result.json"), "更新成功，已验证新程序")
	return os.Remove(filepath.Join(t.Dir, "transaction.json"))
}
func launchApp(target, dir string) (*os.Process, error) {
	cmd := exec.Command(target)
	cmd.Env = append(os.Environ(), "MEDIA_UPDATE_CONFIRM="+dir)
	hide(cmd)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return cmd.Process, nil
}

// RunHelper must run before initializing Wails. True means the process is a helper.
func RunHelper() bool {
	if len(os.Args) != 3 || os.Args[1] != "--apply-update" {
		return false
	}
	path := os.Args[2]
	b, err := os.ReadFile(path)
	if err != nil {
		return true
	}
	var t transaction
	if json.Unmarshal(b, &t) != nil {
		return true
	}
	if filepath.Join(t.Dir, "transaction.json") != filepath.Clean(path) {
		return true
	}
	for i := 0; i < 300 && alive(t.PID); i++ {
		time.Sleep(200 * time.Millisecond)
	}
	if alive(t.PID) {
		_ = atomicJSON(filepath.Join(t.Dir, "result.json"), "主程序未退出，更新已取消")
		_ = os.Remove(path)
		return true
	}
	lock, err := lockFile(filepath.Join(t.Dir, "install.lock"))
	if err != nil {
		return true
	}
	defer lock.Close()
	if err = execute(&t); err != nil {
		_ = rollback(&t)
		_ = atomicJSON(filepath.Join(t.Dir, "result.json"), fmt.Sprintf("更新替换失败，已尝试恢复旧版：%v", err))
		p, _ := launchApp(t.AppBinary, "")
		if p != nil {
			p.Release()
		}
		return true
	}
	_ = os.Remove(filepath.Join(t.Dir, "healthy"))
	p, err := launchApp(t.AppBinary, t.Dir)
	if err == nil {
		for i := 0; i < 300; i++ {
			if _, e := os.Stat(filepath.Join(t.Dir, "healthy")); e == nil {
				_ = finish(&t)
				p.Release()
				return true
			}
			if !alive(p.Pid) {
				break
			}
			time.Sleep(200 * time.Millisecond)
		}
	}
	if p != nil {
		_ = p.Kill()
		_, _ = p.Wait()
	}
	_ = rollback(&t)
	if err == nil {
		err = errors.New("新版未完成启动确认")
	}
	_ = atomicJSON(filepath.Join(t.Dir, "result.json"), fmt.Sprintf("更新启动失败，已尝试恢复旧版：%v", err))
	old, _ := launchApp(t.AppBinary, "")
	if old != nil {
		_ = old.Release()
	}
	return true
}
func ConfirmStartup(dir string) {
	if dir != "" && os.Getenv("MEDIA_UPDATE_CONFIRM") == dir {
		_ = atomicWrite(filepath.Join(dir, "healthy"), []byte("ok"))
		_ = os.Unsetenv("MEDIA_UPDATE_CONFIRM")
	}
}

// Recover only handles interrupted transactions when no helper owns the lock.
func Recover(dir string) error {
	if !filepath.IsAbs(dir) {
		return errors.New("更新目录必须为绝对路径")
	}
	b, err := os.ReadFile(filepath.Join(dir, "transaction.json"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	lock, err := lockFile(filepath.Join(dir, "install.lock"))
	if err != nil {
		return nil
	}
	defer lock.Close()
	var t transaction
	if err = json.Unmarshal(b, &t); err != nil {
		return err
	}
	if t.Dir != dir {
		return errors.New("更新日志路径不匹配")
	}
	if t.Phase == "prepared" && alive(t.PID) {
		return nil
	}
	if t.Phase == "committed" {
		return finish(&t)
	}
	return rollback(&t)
}

func (s *Service) validatePlan(plans []prepared) error {
	selected := map[string]prepared{}
	for _, p := range plans {
		selected[p.ID] = p
	}
	for _, p := range plans {
		for id, req := range p.Release.Requires {
			d, known := s.def(id)
			if !known {
				return fmt.Errorf("%s 依赖未知组件 %s，请手动升级", p.ID, id)
			}
			v := ""
			protocol := d.Protocol
			if next, ok := selected[id]; ok {
				v = next.Release.Version
				protocol = next.Release.Protocol
			} else {
				local := s.local(id)
				if local.Path == "" && req.Optional {
					continue
				}
				v = local.Version
				if v == "" && local.Path != "" {
					v, _ = probeVersion(local.Path, d.VersionArgs)
				}
			}
			if v == "" || protocol != req.Protocol || (req.Min != "" && Compare(v, req.Min) < 0) || (req.Max != "" && Compare(v, req.Max) >= 0) {
				return fmt.Errorf("%s 需要兼容的 %s，请同时选择该组件更新", p.ID, id)
			}
		}
	}
	return nil
}
