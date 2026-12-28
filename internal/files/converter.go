package files

import (
	"archive/zip"
	"context"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/nwaples/rardecode/v2"
)

// SafeImportFile imports srcPath to dstPath using a hardlink when useHardlink is true
// and no in-place mutation is planned, falling back to an atomic copy across filesystems.
// Returns usedHardlink=true if a hardlink was created.
func SafeImportFile(srcPath, dstPath string, useHardlink bool) (usedHardlink bool, err error) {
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o750); err != nil {
		return false, fmt.Errorf("create destination directory: %w", err)
	}

	if useHardlink {
		if err := os.Link(srcPath, dstPath); err == nil {
			return true, nil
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

// ConvertToCBZ converts a CBR (RAR) or PDF file into a new CBZ (ZIP) archive at dstPath.
// The original file is never modified in-place.
func ConvertToCBZ(ctx context.Context, srcPath, dstPath string) error {
	ext := strings.ToLower(filepath.Ext(srcPath))
	tmpDir, err := os.MkdirTemp("", "guttarr-convert-*")
	if err != nil {
		return fmt.Errorf("create temp dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	switch ext {
	case ".cbr", ".rar":
		if err := extractWithRAR(ctx, srcPath, tmpDir); err != nil {
			// Fallback to 7z in case a .cbr is actually a misnamed ZIP/7z archive.
			if err7z := extractWith7z(ctx, srcPath, tmpDir); err7z != nil {
				return fmt.Errorf("rar extract failed (%v); 7z fallback failed (%w)", err, err7z)
			}
		}
	case ".pdf":
		if err := renderPDFPages(ctx, srcPath, tmpDir); err != nil {
			return err
		}
	default:
		return fmt.Errorf("unsupported source format for CBZ conversion: %s", ext)
	}

	return packDirToCBZ(tmpDir, dstPath)
}

func extractWithRAR(ctx context.Context, srcPath, outDir string) error {
	rr, err := rardecode.OpenReader(srcPath)
	if err != nil {
		return err
	}
	defer func() { _ = rr.Close() }()

	cleanOut := filepath.Clean(outDir) + string(os.PathSeparator)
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
		if hdr.IsDir {
			continue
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
		if _, err := io.Copy(out, rr); err != nil {
			_ = out.Close()
			return err
		}
		if err := out.Close(); err != nil {
			return err
		}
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
	cmd := exec.CommandContext(ctx, bin, "x", "-y", "-o"+outDir, srcPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("7z extract failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func renderPDFPages(ctx context.Context, srcPath, outDir string) error {
	if err := extractPDFImagesFast(ctx, srcPath, outDir); err == nil {
		return nil
	} else {
		slog.Debug("pdfimages fast-path unavailable, falling back to pdftoppm", "file", filepath.Base(srcPath), "reason", err)
		// Clean any partial output before falling back to pdftoppm.
		if entries, readErr := os.ReadDir(outDir); readErr == nil {
			for _, e := range entries {
				_ = os.RemoveAll(filepath.Join(outDir, e.Name()))
			}
		}
	}
	return renderPDFWithPdftoppm(ctx, srcPath, outDir)
}

func renderPDFWithPdftoppm(ctx context.Context, srcPath, outDir string) error {
	bin, err := exec.LookPath("pdftoppm")
	if err != nil {
		return fmt.Errorf("pdftoppm binary not found in PATH: %w", err)
	}
	prefix := filepath.Join(outDir, "page")
	cmd := exec.CommandContext(ctx, bin, "-jpeg", "-r", "150", srcPath, prefix)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("pdftoppm failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// extractPDFImagesFast uses poppler's pdfinfo + pdfimages to losslessly extract embedded page images
// when the PDF is a clean 1-image-per-page comic scan (no rotation, no transparency masks, no CMYK).
func extractPDFImagesFast(ctx context.Context, srcPath, outDir string) error {
	pdfinfoBin, err := exec.LookPath("pdfinfo")
	if err != nil {
		return fmt.Errorf("pdfinfo not found: %w", err)
	}
	pdfimagesBin, err := exec.LookPath("pdfimages")
	if err != nil {
		return fmt.Errorf("pdfimages not found: %w", err)
	}

	infoOut, err := exec.CommandContext(ctx, pdfinfoBin, srcPath).CombinedOutput()
	if err != nil {
		return fmt.Errorf("pdfinfo failed: %w", err)
	}
	pageCount, pageRot, err := parsePDFInfo(string(infoOut))
	if err != nil {
		return err
	}
	if pageCount <= 0 {
		return fmt.Errorf("pdf has no pages")
	}
	if pageRot != 0 {
		return fmt.Errorf("pdf has non-zero page rotation (%d)", pageRot)
	}

	listOut, err := exec.CommandContext(ctx, pdfimagesBin, "-list", srcPath).CombinedOutput()
	if err != nil {
		return fmt.Errorf("pdfimages -list failed: %w", err)
	}
	if err := validatePDFImagesList(string(listOut), pageCount); err != nil {
		return err
	}

	prefix := filepath.Join(outDir, "page")
	if out, err := exec.CommandContext(ctx, pdfimagesBin, "-j", "-png", srcPath, prefix).CombinedOutput(); err != nil {
		return fmt.Errorf("pdfimages extract failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}

	entries, err := os.ReadDir(outDir)
	if err != nil {
		return err
	}
	if len(entries) != pageCount {
		return fmt.Errorf("extracted %d images, expected %d", len(entries), pageCount)
	}
	for _, e := range entries {
		if e.IsDir() {
			return fmt.Errorf("unexpected directory in pdfimages output")
		}
		ext := strings.ToLower(filepath.Ext(e.Name()))
		if ext != ".jpg" && ext != ".jpeg" && ext != ".png" {
			return fmt.Errorf("unsupported extracted image format %s", ext)
		}
	}
	return nil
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
	lines := strings.Split(output, "\n")
	sepIdx := -1
	for i, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "---") {
			sepIdx = i
			break
		}
	}
	if sepIdx < 0 {
		return fmt.Errorf("pdfimages -list missing header separator")
	}

	seenPages := make(map[int]int, pageCount)
	for _, line := range lines[sepIdx+1:] {
		fields := strings.Fields(line)
		if len(fields) < 9 {
			continue
		}
		pageNum, err := strconv.Atoi(fields[0])
		if err != nil || pageNum < 1 || pageNum > pageCount {
			return fmt.Errorf("unexpected page number %q in pdfimages -list", fields[0])
		}
		imgType := strings.ToLower(fields[2])
		if imgType != "image" {
			return fmt.Errorf("unsupported image type %q on page %d", imgType, pageNum)
		}
		colorSpace := strings.ToLower(fields[5])
		switch colorSpace {
		case "rgb", "gray", "index":
		default:
			return fmt.Errorf("unsupported color space %q on page %d", colorSpace, pageNum)
		}
		seenPages[pageNum]++
		if seenPages[pageNum] > 1 {
			return fmt.Errorf("multiple images on page %d", pageNum)
		}
	}

	if len(seenPages) != pageCount {
		return fmt.Errorf("only %d of %d pages contain images", len(seenPages), pageCount)
	}
	return nil
}

func packDirToCBZ(srcDir, dstPath string) error {
	var fileList []string
	err := filepath.WalkDir(srcDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() {
			return nil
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
