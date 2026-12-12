package finfo

import (
	"bytes"
	"context"
	"errors"
	"math"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"time"
)

// ErrNoPDFInfo is a missing pdfinfo: PHP takes it for a PDF it cannot read, and so
// does PDFPages, but it is the server's fault and worth reporting.
var ErrNoPDFInfo = errors.New("finfo: pdfinfo is not installed")

var pdfPages = regexp.MustCompile(`(?m)^Pages:\s+(\d+)`)

// PDFPages is how many pages poppler's pdfinfo counts in a PDF, as the PHP controller
// asks it (`Process(['pdfinfo', $path])`, ten seconds): false for one it cannot read,
// or one that is encrypted. A pdfinfo still running after ten seconds is an error, as
// PHP's ProcessTimedOutException is.
func PDFPages(ctx context.Context, content []byte) (int, bool, error) {
	file, err := os.CreateTemp("", "pdfinfo-")
	if err != nil {
		return 0, false, err
	}
	defer os.Remove(file.Name())
	if _, err := file.Write(content); err != nil {
		file.Close()

		return 0, false, err
	}
	if err := file.Close(); err != nil {
		return 0, false, err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "pdfinfo", file.Name()).Output()
	if ctx.Err() != nil {
		return 0, false, errors.New("finfo: pdfinfo ran out of time")
	}
	if errors.Is(err, exec.ErrNotFound) {
		return 0, false, ErrNoPDFInfo
	}
	var exited *exec.ExitError
	if errors.As(err, &exited) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	match := pdfPages.FindSubmatch(out)
	if bytes.Contains(out, []byte("Encrypted:       yes")) || match == nil {
		return 0, false, nil
	}
	pages, err := strconv.Atoi(string(match[1]))
	if err != nil {
		// PHP's (int) of a number past its range.
		pages = math.MaxInt
	}

	return pages, true, nil
}
