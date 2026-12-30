package files

import (
	"archive/zip"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nwaples/rardecode/v2"
)

// ErrArchiveQuota is returned when archive extraction, repacking, or PDF conversion exceeds a configured quota.
var ErrArchiveQuota = errors.New("archive quota exceeded")

var (
	// MaxArchiveEntries bounds the number of entries extracted or rewritten in a single comic archive.
	MaxArchiveEntries = 2000
	// MaxArchiveEntryBytes bounds the uncompressed size of any single entry in a comic archive (100 MiB).
	MaxArchiveEntryBytes int64 = 100 << 20
	// MaxArchiveTotalBytes bounds cumulative uncompressed bytes extracted or rewritten from a single archive (2 GiB).
	MaxArchiveTotalBytes int64 = 2 << 30
	// MaxPDFPages bounds the maximum page count accepted for PDF-to-CBZ conversion.
	MaxPDFPages = 1000
	// SubprocessTimeout caps execution time of external conversion tools (7z, pdfinfo, pdfimages, pdftoppm).
	SubprocessTimeout = 5 * time.Minute
	// PDFTimeoutPerPage adds extra subprocess timeout budget per page beyond 100 pages for large omnibuses.
	PDFTimeoutPerPage = 3 * time.Second
	// MaxPDFSubprocessTimeout caps the scaled subprocess timeout for very large PDFs.
	MaxPDFSubprocessTimeout = 30 * time.Minute
	// PDFConvertMaxWorkers bounds parallel poppler subprocesses for large multi-page PDF conversions.
	PDFConvertMaxWorkers = 4
)

const pdfParallelMinPages = 8

func withSubprocessTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	return withSubprocessTimeoutDuration(ctx, SubprocessTimeout)
}

func withSubprocessTimeoutDuration(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	if _, hasDeadline := ctx.Deadline(); hasDeadline {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, d)
}

func pdfSubprocessTimeout(pageCount int) time.Duration {
	if pageCount <= 100 {
		return SubprocessTimeout
	}
	scaled := SubprocessTimeout + time.Duration(pageCount-100)*PDFTimeoutPerPage
	if MaxPDFSubprocessTimeout > 0 && scaled > MaxPDFSubprocessTimeout {
		if SubprocessTimeout > MaxPDFSubprocessTimeout {
			return SubprocessTimeout
		}
		return MaxPDFSubprocessTimeout
	}
	return scaled
}

type pdfPageRange struct {
	First int
	Last  int
}

func effectivePDFWorkers() int {
	w := runtime.GOMAXPROCS(0)
	if w < 1 {
		w = 1
	}
	if PDFConvertMaxWorkers > 0 && w > PDFConvertMaxWorkers {
		w = PDFConvertMaxWorkers
	}
	return w
}

func buildPDFPageChunks(pageCount, maxWorkers int) []pdfPageRange {
	if pageCount <= 0 {
		return nil
	}
	if maxWorkers <= 1 || pageCount < pdfParallelMinPages {
		return []pdfPageRange{{First: 1, Last: pageCount}}
	}
	n := min(maxWorkers, pageCount)
	base := pageCount / n
	rem := pageCount % n
	chunks := make([]pdfPageRange, 0, n)
	cur := 1
	for i := 0; i < n; i++ {
		sz := base
		if i < rem {
			sz++
		}
		chunks = append(chunks, pdfPageRange{First: cur, Last: cur + sz - 1})
		cur += sz
	}
	return chunks
}

func requireRegularFile(path string) error {
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("refusing to process non-regular file or symlink: %s", filepath.Base(path))
	}
	return nil
}

// SafeImportFile imports srcPath to dstPath using a hardlink when useHardlink is true
// and no in-place mutation is planned, falling back to an atomic copy across filesystems.
// Returns usedHardlink=true if a hardlink was created.
func SafeImportFile(srcPath, dstPath string, useHardlink bool) (usedHardlink bool, err error) {
	if err := requireRegularFile(srcPath); err != nil {
		return false, err
	}
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o750); err != nil {
		return false, fmt.Errorf("create destination directory: %w", err)
	}

	if useHardlink {
		if err := os.Link(srcPath, dstPath); err == nil {
			return true, nil
		} else if errors.Is(err, os.ErrExist) {
			var randBytes [8]byte
			if _, rErr := rand.Read(randBytes[:]); rErr == nil {
				tmpLink := filepath.Join(filepath.Dir(dstPath), ".guttarr-link-"+hex.EncodeToString(randBytes[:])+".tmp")
				if linkErr := os.Link(srcPath, tmpLink); linkErr == nil {
					if renameErr := os.Rename(tmpLink, dstPath); renameErr == nil {
						return true, nil
					}
					_ = os.Remove(tmpLink)
				}
			}
		}
	}

	// Atomic copy via temp file in destination directory.
	in, err := os.Open(srcPath)
	if err != nil {
		return false, fmt.Errorf("open source file: %w", err)
	}
	defer func() { _ = in.Close() }()

	tmp, err := os.CreateTemp(filepath.Dir(dstPath), ".guttarr-copy-*.tmp")
	if err != nil {
		return false, fmt.Errorf("create temp copy: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := io.Copy(tmp, in); err != nil {
		_ = tmp.Close()
		return false, fmt.Errorf("copy file data: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return false, err
	}

	_ = os.Chmod(tmpPath, 0o644)
	if err := os.Rename(tmpPath, dstPath); err != nil {
		return false, fmt.Errorf("finalize copied file: %w", err)
	}
	cleanup = false
	return false, nil
}

// DetectArchiveFormat inspects the file's magic bytes to determine its true archive format
// ("cbz", "cbr", "pdf"), falling back to its filename extension if unreadable or unrecognized.
// This catches misnamed comic files such as RAR4/RAR5 or 7z archives distributed with a .cbz extension.
func DetectArchiveFormat(path string) string {
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(path)), ".")
	f, err := os.Open(path)
	if err != nil {
		return ext
	}
	var hdr [8]byte
	n, _ := io.ReadFull(f, hdr[:])
	_ = f.Close()

	if n >= 4 {
		// ZIP: PK\x03\x04 (local header), PK\x05\x06 (empty zip), PK\x07\x08 (spanned)
		if hdr[0] == 'P' && hdr[1] == 'K' && ((hdr[2] == 3 && hdr[3] == 4) || (hdr[2] == 5 && hdr[3] == 6) || (hdr[2] == 7 && hdr[3] == 8)) {
			if ext == "epub" {
				return "epub"
			}
			return "cbz"
		}
		// PDF: %PDF-
		if n >= 5 && string(hdr[:5]) == "%PDF-" {
			return "pdf"
		}
		// RAR4 (Rar!\x1a\x07\x00) and RAR5 (Rar!\x1a\x07\x01\x00)
		if n >= 6 && hdr[0] == 'R' && hdr[1] == 'a' && hdr[2] == 'r' && hdr[3] == '!' && hdr[4] == 0x1a && hdr[5] == 0x07 {
			return "cbr"
		}
		// 7-Zip: 7z\xbc\xaf\x27\x1c
		if n >= 6 && hdr[0] == '7' && hdr[1] == 'z' && hdr[2] == 0xbc && hdr[3] == 0xaf && hdr[4] == 0x27 && hdr[5] == 0x1c {
			return "cbr"
		}
	}
	return ext
}

// ConvertToCBZ converts a CBR (RAR/7z), PDF, or misnamed archive into a real CBZ (ZIP) archive at dstPath.
// The original file is never modified in-place (writes to a temp file and atomically renames onto dstPath).
func ConvertToCBZ(ctx context.Context, srcPath, dstPath string) error {
	if err := requireRegularFile(srcPath); err != nil {
		return err
	}
	detected := DetectArchiveFormat(srcPath)
	tmpDir, err := os.MkdirTemp("", "guttarr-convert-*")
	if err != nil {
		return fmt.Errorf("create temp dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	switch detected {
	case "cbr", "rar", "7z", "cb7":
		if err := extractWithRAR(ctx, srcPath, tmpDir); err != nil {
			if errors.Is(err, ErrArchiveQuota) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return err
			}
			// Fallback to 7z in case a .cbr is actually a 7z or misnamed archive.
			if err7z := extractWith7z(ctx, srcPath, tmpDir); err7z != nil {
				return fmt.Errorf("rar extract failed (%v); 7z fallback failed (%w)", err, err7z)
			}
		}
	case "cbz", "zip":
		if err := extractWithZIP(ctx, srcPath, tmpDir); err != nil {
			return fmt.Errorf("zip extract failed: %w", err)
		}
	case "pdf":
		if err := renderPDFPages(ctx, srcPath, tmpDir); err != nil {
			return err
		}
	default:
		return fmt.Errorf("unsupported source format for CBZ conversion: %s", detected)
	}

	return packDirToCBZ(tmpDir, dstPath)
}

func extractWithZIP(ctx context.Context, srcPath, outDir string) error {
	zr, err := zip.OpenReader(srcPath)
	if err != nil {
		return err
	}
	defer func() { _ = zr.Close() }()

	if len(zr.File) > MaxArchiveEntries {
		return fmt.Errorf("%w: entry count %d exceeds limit %d", ErrArchiveQuota, len(zr.File), MaxArchiveEntries)
	}

	cleanOut := filepath.Clean(outDir) + string(os.PathSeparator)
	var totalBytes int64
	for _, f := range zr.File {
		if err := ctx.Err(); err != nil {
			return err
		}
		if f.FileInfo().IsDir() || f.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if int64(f.UncompressedSize64) > MaxArchiveEntryBytes {
			return fmt.Errorf("%w: entry %s size %d exceeds limit %d bytes", ErrArchiveQuota, f.Name, f.UncompressedSize64, MaxArchiveEntryBytes)
		}
		remaining := MaxArchiveTotalBytes - totalBytes
		if remaining < 0 {
			return fmt.Errorf("%w: total size limit %d bytes exceeded", ErrArchiveQuota, MaxArchiveTotalBytes)
		}
		target := filepath.Join(outDir, filepath.FromSlash(f.Name))
		if !strings.HasPrefix(filepath.Clean(target), cleanOut) {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		out, err := os.Create(target)
		if err != nil {
			_ = rc.Close()
			return err
		}
		limit := min(MaxArchiveEntryBytes, remaining)
		n, copyErr := io.Copy(out, io.LimitReader(rc, limit+1))
		_ = rc.Close()
		closeErr := out.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
		if n > limit {
			return fmt.Errorf("%w: decompression limit exceeded for %s", ErrArchiveQuota, f.Name)
		}
		totalBytes += n
	}
	return nil
}

func extractWithRAR(ctx context.Context, srcPath, outDir string) error {
	rr, err := rardecode.OpenReader(srcPath)
	if err != nil {
		return err
	}
	defer func() { _ = rr.Close() }()

	cleanOut := filepath.Clean(outDir) + string(os.PathSeparator)
	entryCount := 0
	var totalBytes int64
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		hdr, err := rr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		entryCount++
		if entryCount > MaxArchiveEntries {
			return fmt.Errorf("%w: entry count exceeds limit %d", ErrArchiveQuota, MaxArchiveEntries)
		}
		if hdr.IsDir || hdr.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if hdr.UnPackedSize > MaxArchiveEntryBytes {
			return fmt.Errorf("%w: entry %s size %d exceeds limit %d bytes", ErrArchiveQuota, hdr.Name, hdr.UnPackedSize, MaxArchiveEntryBytes)
		}
		remaining := MaxArchiveTotalBytes - totalBytes
		if remaining < 0 {
			return fmt.Errorf("%w: total size limit %d bytes exceeded", ErrArchiveQuota, MaxArchiveTotalBytes)
		}
		// Guard against path traversal.
		target := filepath.Join(outDir, filepath.FromSlash(hdr.Name))
		if !strings.HasPrefix(filepath.Clean(target), cleanOut) {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
			return err
		}
		out, err := os.Create(target)
		if err != nil {
			return err
		}
		limit := min(MaxArchiveEntryBytes, remaining)
		n, copyErr := io.Copy(out, io.LimitReader(rr, limit+1))
		closeErr := out.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
		if n > limit {
			return fmt.Errorf("%w: decompression limit exceeded for %s", ErrArchiveQuota, hdr.Name)
		}
		totalBytes += n
	}
	return nil
}

func extractWith7z(ctx context.Context, srcPath, outDir string) error {
	bin, err := exec.LookPath("7z")
	if err != nil {
		bin, err = exec.LookPath("7zz")
		if err != nil {
			return fmt.Errorf("7z binary not found in PATH: %w", err)
		}
	}
	subCtx, cancel := withSubprocessTimeout(ctx)
	defer cancel()

	outArg := "-o" + outDir
	cmd := exec.CommandContext(subCtx, bin, "x", "-y", outArg, "--", srcPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("7z extract failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func renderPDFPages(ctx context.Context, srcPath, outDir string) error {
	// Fail closed: require pdfinfo to verify 1 <= pageCount <= MaxPDFPages before invoking any renderer.
	pdfinfoBin, err := exec.LookPath("pdfinfo")
	if err != nil {
		return fmt.Errorf("pdfinfo binary is required to enforce PDF page quota: %w", err)
	}
	subCtx, cancel := withSubprocessTimeout(ctx)
	infoOut, infoErr := exec.CommandContext(subCtx, pdfinfoBin, "--", srcPath).CombinedOutput()
	cancel()
	if infoErr != nil {
		return fmt.Errorf("pdfinfo page-count check failed: %w", infoErr)
	}
	pageCount, pageRot, parseErr := parsePDFInfo(string(infoOut))
	if parseErr != nil {
		return fmt.Errorf("unable to verify PDF page count: %w", parseErr)
	}
	if pageCount <= 0 {
		return fmt.Errorf("pdf has no pages")
	}
	if pageCount > MaxPDFPages {
		return fmt.Errorf("%w: pdf page count %d exceeds limit %d", ErrArchiveQuota, pageCount, MaxPDFPages)
	}

	if err := extractPDFImagesFast(ctx, srcPath, outDir, pageCount, pageRot); err == nil {
		return nil
	} else {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		slog.Debug("pdfimages fast-path unavailable, falling back to pdftoppm", "file", filepath.Base(srcPath), "reason", err)
		// Clean any partial output before falling back to pdftoppm.
		if entries, readErr := os.ReadDir(outDir); readErr == nil {
			for _, e := range entries {
				_ = os.RemoveAll(filepath.Join(outDir, e.Name()))
			}
		}
	}
	return renderPDFWithPdftoppm(ctx, srcPath, outDir, pageCount)
}

func renderPDFWithPdftoppm(ctx context.Context, srcPath, outDir string, pageCount int) error {
	bin, err := exec.LookPath("pdftoppm")
	if err != nil {
		return fmt.Errorf("pdftoppm binary not found in PATH: %w", err)
	}
	subCtx, cancel := withSubprocessTimeoutDuration(ctx, pdfSubprocessTimeout(pageCount))
	defer cancel()

	chunks := buildPDFPageChunks(pageCount, effectivePDFWorkers())
	if err := runPDFPageChunks(subCtx, outDir, chunks, func(runCtx context.Context, rng pdfPageRange, prefix string) error {
		args := []string{"-jpeg", "-r", "150"}
		if len(chunks) > 1 {
			args = append(args, "-f", strconv.Itoa(rng.First), "-l", strconv.Itoa(rng.Last))
		}
		args = append(args, "--", srcPath, prefix)
		if out, runErr := exec.CommandContext(runCtx, bin, args...).CombinedOutput(); runErr != nil {
			if runCtx.Err() != nil {
				return runCtx.Err()
			}
			return fmt.Errorf("pdftoppm failed: %w (%s)", runErr, strings.TrimSpace(string(out)))
		}
		return nil
	}, pageCount); err != nil {
		return err
	}
	return nil
}

// extractPDFImagesFast uses poppler's pdfimages to losslessly extract embedded page images
// when the PDF is a clean 1-image-per-page comic scan (no rotation, no transparency masks, no CMYK).
// Multi-page PDFs with non-JPEG (e.g. FlateDecode) images are extracted in bounded parallel page ranges.
func extractPDFImagesFast(ctx context.Context, srcPath, outDir string, pageCount, pageRot int) error {
	pdfimagesBin, err := exec.LookPath("pdfimages")
	if err != nil {
		return fmt.Errorf("pdfimages not found: %w", err)
	}
	if pageCount <= 0 {
		return fmt.Errorf("pdf has no pages")
	}
	if pageCount > MaxPDFPages {
		return fmt.Errorf("pdf page quota exceeded (%d > %d pages)", pageCount, MaxPDFPages)
	}
	if pageRot != 0 {
		return fmt.Errorf("pdf has non-zero page rotation (%d)", pageRot)
	}

	listCtx, listCancel := withSubprocessTimeoutDuration(ctx, pdfSubprocessTimeout(pageCount))
	listOut, err := exec.CommandContext(listCtx, pdfimagesBin, "-list", "--", srcPath).CombinedOutput()
	listCtxErr := listCtx.Err()
	listCancel()
	if err != nil {
		if listCtxErr != nil {
			return listCtxErr
		}
		return fmt.Errorf("pdfimages -list failed: %w", err)
	}
	hasNonJPEG, err := inspectPDFImagesList(string(listOut), pageCount)
	if err != nil {
		return err
	}

	workers := 1
	if hasNonJPEG {
		workers = effectivePDFWorkers()
	}
	chunks := buildPDFPageChunks(pageCount, workers)

	subCtx, cancel := withSubprocessTimeoutDuration(ctx, pdfSubprocessTimeout(pageCount))
	defer cancel()

	return runPDFPageChunks(subCtx, outDir, chunks, func(runCtx context.Context, rng pdfPageRange, prefix string) error {
		args := []string{"-j", "-png"}
		if len(chunks) > 1 {
			args = append(args, "-f", strconv.Itoa(rng.First), "-l", strconv.Itoa(rng.Last))
		}
		args = append(args, "--", srcPath, prefix)
		if out, runErr := exec.CommandContext(runCtx, pdfimagesBin, args...).CombinedOutput(); runErr != nil {
			if runCtx.Err() != nil {
				return runCtx.Err()
			}
			return fmt.Errorf("pdfimages extract failed: %w (%s)", runErr, strings.TrimSpace(string(out)))
		}
		return nil
	}, pageCount)
}

func runPDFPageChunks(
	ctx context.Context,
	outDir string,
	chunks []pdfPageRange,
	runChunk func(runCtx context.Context, rng pdfPageRange, prefix string) error,
	expectedTotal int,
) error {
	runCtx, cancelAll := context.WithCancel(ctx)
	defer cancelAll()

	chunkDirs := make([]string, len(chunks))
	for i := range chunks {
		dir := filepath.Join(outDir, fmt.Sprintf(".chunk-%04d", i))
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return err
		}
		chunkDirs[i] = dir
	}

	var (
		wg       sync.WaitGroup
		errMu    sync.Mutex
		firstErr error
	)
	for i, rng := range chunks {
		wg.Add(1)
		go func(idx int, r pdfPageRange, dir string) {
			defer wg.Done()
			if err := runChunk(runCtx, r, filepath.Join(dir, "page")); err != nil {
				errMu.Lock()
				if firstErr == nil {
					firstErr = err
					cancelAll()
				}
				errMu.Unlock()
			}
		}(i, rng, chunkDirs[i])
	}
	wg.Wait()
	if firstErr != nil {
		return firstErr
	}

	// Flatten chunk outputs into deterministic 1-based page-0001.<ext> filenames in exact page order.
	pageSeq := 0
	for i, dir := range chunkDirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			if e.IsDir() {
				return fmt.Errorf("unexpected directory in PDF extraction output")
			}
			ext := strings.ToLower(filepath.Ext(e.Name()))
			if ext != ".jpg" && ext != ".jpeg" && ext != ".png" {
				return fmt.Errorf("unsupported extracted image format %s", ext)
			}
			names = append(names, e.Name())
		}
		expectedChunk := chunks[i].Last - chunks[i].First + 1
		if len(names) != expectedChunk {
			return fmt.Errorf("extracted %d images for pages %d-%d, expected %d", len(names), chunks[i].First, chunks[i].Last, expectedChunk)
		}
		sortPDFChunkFilenames(names)
		for _, name := range names {
			pageSeq++
			ext := strings.ToLower(filepath.Ext(name))
			dstName := fmt.Sprintf("page-%04d%s", pageSeq, ext)
			if err := os.Rename(filepath.Join(dir, name), filepath.Join(outDir, dstName)); err != nil {
				return err
			}
		}
		_ = os.RemoveAll(dir)
	}
	if pageSeq != expectedTotal {
		return fmt.Errorf("extracted %d images, expected %d", pageSeq, expectedTotal)
	}
	return nil
}

func sortPDFChunkFilenames(names []string) {
	extractNum := func(name string) (int, bool) {
		stem := strings.TrimSuffix(name, filepath.Ext(name))
		idx := strings.LastIndex(stem, "-")
		if idx < 0 || idx+1 >= len(stem) {
			return 0, false
		}
		n, err := strconv.Atoi(stem[idx+1:])
		return n, err == nil
	}
	sort.Slice(names, func(i, j int) bool {
		ni, oki := extractNum(names[i])
		nj, okj := extractNum(names[j])
		if oki && okj && ni != nj {
			return ni < nj
		}
		return names[i] < names[j]
	})
}

func parsePDFInfo(output string) (pages int, rot int, err error) {
	foundPages := false
	for _, line := range strings.Split(output, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key := strings.TrimSpace(k)
		val := strings.TrimSpace(v)
		switch key {
		case "Pages":
			n, convErr := strconv.Atoi(val)
			if convErr != nil {
				return 0, 0, fmt.Errorf("invalid Pages value %q", val)
			}
			pages = n
			foundPages = true
		case "Page rot":
			n, convErr := strconv.Atoi(val)
			if convErr == nil {
				rot = n
			}
		}
	}
	if !foundPages {
		return 0, 0, fmt.Errorf("pdfinfo output missing Pages field")
	}
	return pages, rot, nil
}

// validatePDFImagesList verifies that every page 1..pageCount contains exactly one plain
// non-CMYK image with no masks/stencils, making lossless pdfimages extraction safe.
func validatePDFImagesList(output string, pageCount int) error {
	_, err := inspectPDFImagesList(output, pageCount)
	return err
}

// inspectPDFImagesList validates pdfimages -list output and reports whether any embedded page
// uses a non-JPEG encoding (e.g. FlateDecode "image") that benefits from parallel PNG conversion.
func inspectPDFImagesList(output string, pageCount int) (hasNonJPEG bool, err error) {
	lines := strings.Split(output, "\n")
	sepIdx := -1
	for i, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "---") {
			sepIdx = i
			break
		}
	}
	if sepIdx < 0 {
		return false, fmt.Errorf("pdfimages -list missing header separator")
	}

	seenPages := make(map[int]int, pageCount)
	for _, line := range lines[sepIdx+1:] {
		fields := strings.Fields(line)
		if len(fields) < 9 {
			continue
		}
		pageNum, convErr := strconv.Atoi(fields[0])
		if convErr != nil || pageNum < 1 || pageNum > pageCount {
			return false, fmt.Errorf("unexpected page number %q in pdfimages -list", fields[0])
		}
		imgType := strings.ToLower(fields[2])
		if imgType != "image" {
			return false, fmt.Errorf("unsupported image type %q on page %d", imgType, pageNum)
		}
		colorSpace := strings.ToLower(fields[5])
		switch colorSpace {
		case "rgb", "gray", "index":
		default:
			return false, fmt.Errorf("unsupported color space %q on page %d", colorSpace, pageNum)
		}
		enc := strings.ToLower(fields[8])
		if enc != "jpeg" {
			hasNonJPEG = true
		}
		seenPages[pageNum]++
		if seenPages[pageNum] > 1 {
			return false, fmt.Errorf("multiple images on page %d", pageNum)
		}
	}

	if len(seenPages) != pageCount {
		return false, fmt.Errorf("only %d of %d pages contain images", len(seenPages), pageCount)
	}
	return hasNonJPEG, nil
}

func packDirToCBZ(srcDir, dstPath string) error {
	var fileList []string
	var totalBytes int64
	err := filepath.WalkDir(srcDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() {
			return nil
		}
		// Never pack symlinks or special files (e.g. extracted by 7z).
		if !d.Type().IsRegular() {
			return nil
		}
		if len(fileList) >= MaxArchiveEntries {
			return fmt.Errorf("%w: entry count exceeds limit %d", ErrArchiveQuota, MaxArchiveEntries)
		}
		fi, infoErr := d.Info()
		if infoErr != nil {
			return infoErr
		}
		if fi.Size() > MaxArchiveEntryBytes {
			return fmt.Errorf("%w: entry %s size %d exceeds limit %d bytes", ErrArchiveQuota, d.Name(), fi.Size(), MaxArchiveEntryBytes)
		}
		totalBytes += fi.Size()
		if totalBytes > MaxArchiveTotalBytes {
			return fmt.Errorf("%w: total size limit %d bytes exceeded", ErrArchiveQuota, MaxArchiveTotalBytes)
		}
		fileList = append(fileList, path)
		return nil
	})
	if err != nil {
		return err
	}
	if len(fileList) == 0 {
		return fmt.Errorf("no pages extracted for CBZ archive")
	}
	sort.Strings(fileList)

	if err := os.MkdirAll(filepath.Dir(dstPath), 0o750); err != nil {
		return fmt.Errorf("create destination directory: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(dstPath), ".guttarr-conv-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	zw := zip.NewWriter(tmp)
	for _, fullPath := range fileList {
		rel, err := filepath.Rel(srcDir, fullPath)
		if err != nil {
			continue
		}
		method := zip.Deflate
		switch strings.ToLower(filepath.Ext(fullPath)) {
		case ".jpg", ".jpeg", ".png", ".webp", ".gif":
			// Already-compressed images gain nothing from Deflate and pack much faster with Store.
			method = zip.Store
		}
		w, err := zw.CreateHeader(&zip.FileHeader{
			Name:   filepath.ToSlash(rel),
			Method: method,
		})
		if err != nil {
			_ = zw.Close()
			_ = tmp.Close()
			return err
		}
		in, err := os.Open(fullPath)
		if err != nil {
			_ = zw.Close()
			_ = tmp.Close()
			return err
		}
		_, copyErr := io.Copy(w, in)
		_ = in.Close()
		if copyErr != nil {
			_ = zw.Close()
			_ = tmp.Close()
			return copyErr
		}
	}

	if err := zw.Close(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}

	_ = os.Chmod(tmpPath, 0o644)
	if err := os.Rename(tmpPath, dstPath); err != nil {
		return err
	}
	cleanup = false
	return nil
}
