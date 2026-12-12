package terminal

import (
	"bufio"
	"io"
	"os"
	"os/signal"
	"strings"

	"golang.org/x/term"
)

func ReadPassword(r io.Reader) (string, bool, error) {
	if file, ok := r.(*os.File); ok {
		fd := int(file.Fd())
		if term.IsTerminal(fd) {
			password, err := readHidden(fd)
			return string(password), true, err
		}
		info, err := file.Stat()
		if err != nil {
			return "", false, err
		}
		if info.Mode()&os.ModeCharDevice != 0 {
			return "", false, os.ErrInvalid
		}
	}
	line, err := bufio.NewReader(r).ReadString('\n')
	if err != nil && err != io.EOF {
		return "", false, err
	}
	return strings.TrimRight(line, "\r\n"), false, nil
}

// Restore the original terminal flags even when an interrupt terminates the CLI.
func readHidden(fd int) ([]byte, error) {
	state, err := term.GetState(fd)
	if err != nil {
		return nil, err
	}
	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, os.Interrupt)
	defer signal.Stop(interrupt)
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-interrupt:
			_ = term.Restore(fd, state)
			os.Exit(130)
		case <-done:
		}
	}()
	return term.ReadPassword(fd)
}
