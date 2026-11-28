package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

const (
	termShareUnitPath = "/etc/systemd/system/term-share.service"
	tunnelUnitPath    = "/etc/systemd/system/term-share-tunnel.service"
)

type serviceAccount struct {
	user  string
	group string
	home  string
	env   []string
}

type menu struct {
	in  *bufio.Reader
	out io.Writer
	cfg config
}

func runMenu(cfg config) error {
	if !isTerminal(os.Stdin) || !isTerminal(os.Stdout) {
		return errors.New("menu requires a terminal; use term-share -serve to start the server")
	}
	m := &menu{in: bufio.NewReader(os.Stdin), out: os.Stdout, cfg: cfg}
	return m.run()
}

func (m *menu) run() error {
	for {
		fmt.Fprint(m.out, `
term-share

  1) Создать/обновить systemd-сервисы
  2) Включить сервисы
  3) Выключить сервисы
  4) Статус сервисов
  5) Запустить term-share один раз
  6) Запустить cloudflared tunnel
  0) Выход

Выбор: `)

		choice, err := m.readLine()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}

		var actionErr error
		switch strings.TrimSpace(choice) {
		case "1":
			actionErr = m.createServices()
		case "2":
			actionErr = m.toggleServices(true)
		case "3":
			actionErr = m.toggleServices(false)
		case "4":
			actionErr = m.status()
		case "5":
			actionErr = m.runServer()
		case "6":
			actionErr = m.runTunnel()
		case "0", "q", "Q":
			return nil
		default:
			continue
		}
		if actionErr != nil {
			fmt.Fprintf(m.out, "\nОшибка: %v\n", actionErr)
		}
	}
}

func (m *menu) readLine() (string, error) {
	line, err := m.in.ReadString('\n')
	if err != nil {
		if errors.Is(err, io.EOF) && line != "" {
			return strings.TrimRight(line, "\r\n"), nil
		}
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}

func (m *menu) ask(prompt, def string) (string, error) {
	if def == "" {
		fmt.Fprintf(m.out, "%s: ", prompt)
	} else {
		fmt.Fprintf(m.out, "%s [%s]: ", prompt, def)
	}
	line, err := m.readLine()
	if err != nil {
		return "", err
	}
	if line = strings.TrimSpace(line); line == "" {
		return def, nil
	}
	return line, nil
}

func (m *menu) confirm(prompt string) (bool, error) {
	line, err := m.ask(prompt+" [y/N]", "")
	if err != nil {
		return false, err
	}
	switch strings.ToLower(line) {
	case "y", "yes", "д", "да":
		return true, nil
	}
	return false, nil
}

func (m *menu) createServices() error {
	bin, err := os.Executable()
	if err != nil {
		return err
	}
	if resolved, err := filepath.EvalSymlinks(bin); err == nil {
		bin = resolved
	}

	acct, err := currentServiceAccount()
	if err != nil {
		return err
	}
	addr, err := m.ask("Адрес сервера", m.currentAddr())
	if err != nil {
		return err
	}
	if err := validateAddr(addr); err != nil {
		return err
	}

	cloudflared, cloudflaredErr := exec.LookPath("cloudflared")

	if fileExists(termShareUnitPath) || fileExists(tunnelUnitPath) {
		ok, err := m.confirm("Сервисы уже установлены, перезаписать файлы?")
		if err != nil {
			return err
		}
		if !ok {
			return nil
		}
	}

	if err := installUnit(termShareUnitPath, termShareUnitContent(acct, bin, addr), m.out); err != nil {
		return fmt.Errorf("%s: %w", termShareUnitPath, err)
	}
	fmt.Fprintf(m.out, "\nСоздан %s\n", termShareUnitPath)

	if cloudflaredErr != nil {
		fmt.Fprintln(m.out, "cloudflared не найден в PATH — сервис туннеля не создан")
	} else {
		if err := installUnit(tunnelUnitPath, tunnelUnitContent(acct, cloudflared, addr), m.out); err != nil {
			return fmt.Errorf("%s: %w", tunnelUnitPath, err)
		}
		fmt.Fprintf(m.out, "Создан %s\n", tunnelUnitPath)
	}

	if err := privileged(m.out, "systemctl", "daemon-reload"); err != nil {
		return err
	}
	fmt.Fprintln(m.out, "systemd перечитал конфигурацию; пункт 2 включает сервисы")
	return nil
}

func (m *menu) toggleServices(enable bool) error {
	units, err := m.chooseUnits()
	if err != nil || len(units) == 0 {
		return err
	}

	action := "disable"
	if enable {
		action = "enable"
	}
	args := append([]string{action, "--now"}, units...)
	if err := privileged(m.out, "systemctl", args...); err != nil {
		return err
	}
	if enable {
		fmt.Fprintf(m.out, "\nВключены: %s\n", strings.Join(units, ", "))
	} else {
		fmt.Fprintf(m.out, "\nВыключены: %s\n", strings.Join(units, ", "))
	}
	return nil
}

func (m *menu) chooseUnits() ([]string, error) {
	choice, err := m.ask("Сервис: 1 — term-share, 2 — туннель, 3 — оба", "3")
	if err != nil {
		return nil, err
	}

	var units []string
	switch strings.ToLower(choice) {
	case "1", "term-share":
		units = []string{"term-share.service"}
	case "2", "туннель", "tunnel":
		units = []string{"term-share-tunnel.service"}
	case "3", "оба", "both":
		units = []string{"term-share.service", "term-share-tunnel.service"}
	default:
		return nil, fmt.Errorf("неизвестный выбор: %s", choice)
	}

	for _, unit := range units {
		if !fileExists(unitPath(unit)) {
			return nil, fmt.Errorf("%s не создан; сначала выберите пункт 1", unitPath(unit))
		}
	}
	return units, nil
}

func (m *menu) status() error {
	for _, unit := range []string{"term-share.service", "term-share-tunnel.service"} {
		fmt.Fprintf(m.out, "\n== %s ==\n", unit)
		if !fileExists(unitPath(unit)) {
			fmt.Fprintln(m.out, "сервис не создан (пункт 1)")
			continue
		}
		cmd := exec.Command("systemctl", "status", "--no-pager", "--lines=10", unit)
		cmd.Stdout = m.out
		cmd.Stderr = m.out
		_ = cmd.Run()
	}
	fmt.Fprintln(m.out, "\nЖурнал туннеля: journalctl -u term-share-tunnel -f")
	return nil
}

func (m *menu) runServer() error {
	bin, err := os.Executable()
	if err != nil {
		return err
	}
	if resolved, err := filepath.EvalSymlinks(bin); err == nil {
		bin = resolved
	}
	args := []string{"-serve", "-addr", m.currentAddr()}
	fmt.Fprintf(m.out, "\nЗапускаю %s %s\n", bin, strings.Join(args, " "))
	return syscall.Exec(bin, append([]string{bin}, args...), os.Environ())
}

func (m *menu) runTunnel() error {
	cloudflared, err := exec.LookPath("cloudflared")
	if err != nil {
		return errors.New("cloudflared не найден в PATH")
	}
	url := "http://" + dialAddr(m.currentAddr())
	args := []string{"tunnel", "--url", url}
	fmt.Fprintf(m.out, "\nЗапускаю cloudflared tunnel --url %s\n", url)
	return syscall.Exec(cloudflared, append([]string{cloudflared}, args...), os.Environ())
}

func (m *menu) currentAddr() string {
	if addr := execStartAddr(termShareUnitPath); addr != "" {
		return addr
	}
	return m.cfg.addr
}

func currentServiceAccount() (serviceAccount, error) {
	name := os.Getenv("SUDO_USER")
	if os.Geteuid() != 0 || name == "" {
		u, err := user.Current()
		if err != nil {
			return serviceAccount{}, err
		}
		name = u.Username
	}

	u, err := user.Lookup(name)
	if err != nil {
		return serviceAccount{}, err
	}
	group, err := user.LookupGroupId(u.Gid)
	if err != nil {
		return serviceAccount{}, err
	}
	if u.HomeDir == "" {
		return serviceAccount{}, errors.New("не удалось определить домашний каталог пользователя")
	}

	acct := serviceAccount{
		user:  u.Username,
		group: group.Name,
		home:  u.HomeDir,
		env:   []string{"HOME=" + u.HomeDir},
	}
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		acct.env = append(acct.env, "XDG_CONFIG_HOME="+xdg)
	}
	return acct, nil
}

func termShareUnitContent(acct serviceAccount, bin, addr string) string {
	var b strings.Builder
	b.WriteString("[Unit]\n")
	b.WriteString("Description=term-share web terminal\n")
	b.WriteString("After=network-online.target\n")
	b.WriteString("Wants=network-online.target\n\n")
	b.WriteString("[Service]\n")
	b.WriteString("Type=simple\n")
	fmt.Fprintf(&b, "User=%s\n", acct.user)
	fmt.Fprintf(&b, "Group=%s\n", acct.group)
	for _, env := range acct.env {
		fmt.Fprintf(&b, "Environment=%s\n", systemdEnvQuote(env))
	}
	fmt.Fprintf(&b, "ExecStart=%s -serve -addr %s\n", systemdQuote(bin), systemdQuote(addr))
	b.WriteString("Restart=on-failure\n")
	b.WriteString("RestartSec=2\n\n")
	b.WriteString("[Install]\n")
	b.WriteString("WantedBy=multi-user.target\n")
	return b.String()
}

func tunnelUnitContent(acct serviceAccount, cloudflared, addr string) string {
	var b strings.Builder
	b.WriteString("[Unit]\n")
	b.WriteString("Description=term-share Cloudflare quick tunnel\n")
	b.WriteString("After=network-online.target term-share.service\n")
	b.WriteString("Wants=network-online.target term-share.service\n\n")
	b.WriteString("[Service]\n")
	b.WriteString("Type=simple\n")
	fmt.Fprintf(&b, "User=%s\n", acct.user)
	fmt.Fprintf(&b, "Group=%s\n", acct.group)
	fmt.Fprintf(&b, "ExecStart=%s tunnel --url %s\n", systemdQuote(cloudflared), systemdQuote("http://"+dialAddr(addr)))
	b.WriteString("Restart=on-failure\n")
	b.WriteString("RestartSec=5\n\n")
	b.WriteString("[Install]\n")
	b.WriteString("WantedBy=multi-user.target\n")
	return b.String()
}

func systemdQuote(s string) string {
	s = strings.ReplaceAll(s, "%", "%%")
	s = strings.ReplaceAll(s, "$", "$$")
	s = strings.ReplaceAll(s, "\\", "\\\\")
	s = strings.ReplaceAll(s, "\"", "\\\"")
	s = strings.ReplaceAll(s, "\n", " ")
	return `"` + s + `"`
}

func systemdEnvQuote(s string) string {
	s = strings.ReplaceAll(s, "\\", "\\\\")
	s = strings.ReplaceAll(s, "\"", "\\\"")
	s = strings.ReplaceAll(s, "\n", " ")
	return `"` + s + `"`
}

func validateAddr(addr string) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("адрес должен быть в формате host:port: %w", err)
	}
	if host == "" {
		return errors.New("в адресе не указан host")
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return fmt.Errorf("некорректный порт: %s", port)
	}
	return nil
}

func dialAddr(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	if host == "" || host == "0.0.0.0" || host == "::" || host == "[::]" {
		host = "127.0.0.1"
	}
	return net.JoinHostPort(host, port)
}

func execStartAddr(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "ExecStart=") {
			continue
		}
		fields := strings.Fields(strings.TrimPrefix(line, "ExecStart="))
		for i, field := range fields {
			if field == "-addr" && i+1 < len(fields) {
				return strings.Trim(fields[i+1], `"'`)
			}
		}
	}
	return ""
}

func installUnit(path, content string, out io.Writer) error {
	tmp, err := os.CreateTemp("", "term-share-unit-*.service")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())

	if _, err := tmp.WriteString(content); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return privileged(out, "install", "-m", "0644", tmp.Name(), path)
}

func privileged(out io.Writer, name string, args ...string) error {
	var cmd *exec.Cmd
	if os.Geteuid() == 0 {
		cmd = exec.Command(name, args...)
	} else {
		cmd = exec.Command("sudo", append([]string{name}, args...)...)
	}
	cmd.Stdin = os.Stdin
	cmd.Stdout = out
	cmd.Stderr = out
	return cmd.Run()
}

func unitPath(unit string) string {
	return filepath.Join("/etc/systemd/system", unit)
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
