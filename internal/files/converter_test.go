package files

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParsePDFInfo(t *testing.T) {
	pages, rot, err := parsePDFInfo(`Title:           Monstress Tome 07
Pages:           183
Page size:       3240 x 4884 pts
Page rot:        0
`)
	require.NoError(t, err)
	assert.Equal(t, 183, pages)
	assert.Equal(t, 0, rot)

	pages, rot, err = parsePDFInfo("Pages: 12\nPage rot: 90\n")
	require.NoError(t, err)
	assert.Equal(t, 12, pages)
	assert.Equal(t, 90, rot)

	_, _, err = parsePDFInfo("Title: Broken\n")
	assert.Error(t, err)
}

func TestValidatePDFImagesList(t *testing.T) {
	header := `page   num  type   width height color comp bpc  enc interp  object ID x-ppi y-ppi size ratio
--------------------------------------------------------------------------------------------
`

	// Clean 1-image-per-page RGB JPEG comic PDF -> eligible for lossless pdfimages fast-path.
	clean := header +
		"   1     0 image    3240  4884  rgb     3   8  jpeg   no         1  0    72    72 2366K 5.1%\n" +
		"   2     1 image    3256  4910  gray    1   8  jpeg   no         5  0    72    72  994K 2.1%\n"
	assert.NoError(t, validatePDFImagesList(clean, 2))

	// Soft mask present -> must fall back to pdftoppm.
	withMask := header +
		"   1     0 image    1000  1500  rgb     3   8  jpeg   no         1  0    72    72 500K 5.0%\n" +
		"   1     1 smask    1000  1500  gray    1   8  image  no         2  0    72    72 100K 1.0%\n"
	assert.ErrorContains(t, validatePDFImagesList(withMask, 1), "unsupported image type")

	// CMYK color space -> must fall back to pdftoppm so colors are converted to sRGB.
	withCMYK := header +
		"   1     0 image    1000  1500  cmyk    4   8  jpeg   no         1  0    72    72 500K 5.0%\n"
	assert.ErrorContains(t, validatePDFImagesList(withCMYK, 1), "unsupported color space")

	// Missing image on page 2 (e.g. vector text page) -> must fall back to pdftoppm.
	missingPage := header +
		"   1     0 image    1000  1500  rgb     3   8  jpeg   no         1  0    72    72 500K 5.0%\n"
	assert.ErrorContains(t, validatePDFImagesList(missingPage, 2), "only 1 of 2 pages")

	// Multiple tiled images on same page -> must fall back to pdftoppm.
	tiledPage := header +
		"   1     0 image    1000   750  rgb     3   8  jpeg   no         1  0    72    72 250K 5.0%\n" +
		"   1     1 image    1000   750  rgb     3   8  jpeg   no         2  0    72    72 250K 5.0%\n"
	assert.ErrorContains(t, validatePDFImagesList(tiledPage, 1), "multiple images on page 1")
}

// buildSingleImagePDF creates a minimal valid 1-page PDF embedding a real JPEG image.
func buildSingleImagePDF(t *testing.T, width, height int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			img.Set(x, y, color.RGBA{R: 200, G: 120, B: 40, A: 255})
		}
	}
	var jpgBuf bytes.Buffer
	require.NoError(t, jpeg.Encode(&jpgBuf, img, &jpeg.Options{Quality: 85}))
	jpgBytes := jpgBuf.Bytes()

	contentStream := fmt.Sprintf("q %d 0 0 %d 0 0 cm /Im0 Do Q\n", width, height)

	var pdf bytes.Buffer
	offsets := make([]int, 6)
	pdf.WriteString("%PDF-1.4\n")

	offsets[1] = pdf.Len()
	pdf.WriteString("1 0 obj << /Type /Catalog /Pages 2 0 R >> endobj\n")

	offsets[2] = pdf.Len()
	pdf.WriteString("2 0 obj << /Type /Pages /Kids [3 0 R] /Count 1 >> endobj\n")

	offsets[3] = pdf.Len()
	fmt.Fprintf(&pdf, "3 0 obj << /Type /Page /Parent 2 0 R /MediaBox [0 0 %d %d] /Resources << /XObject << /Im0 4 0 R >> >> /Contents 5 0 R >> endobj\n", width, height)

	offsets[4] = pdf.Len()
	fmt.Fprintf(&pdf, "4 0 obj << /Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /DCTDecode /Length %d >> stream\n", width, height, len(jpgBytes))
	pdf.Write(jpgBytes)
	pdf.WriteString("\nendstream endobj\n")

	offsets[5] = pdf.Len()
	fmt.Fprintf(&pdf, "5 0 obj << /Length %d >> stream\n%sendstream endobj\n", len(contentStream), contentStream)

	xrefStart := pdf.Len()
	pdf.WriteString("xref\n0 6\n0000000000 65535 f \n")
	for i := 1; i <= 5; i++ {
		fmt.Fprintf(&pdf, "%010d 00000 n \n", offsets[i])
	}
	fmt.Fprintf(&pdf, "trailer << /Size 6 /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", xrefStart)
	return pdf.Bytes()
}

func TestConvertPDFToCBZUsesFastPathAndStoreCompression(t *testing.T) {
	if _, err := exec.LookPath("pdfimages"); err != nil {
		t.Skip("poppler pdfimages not installed in test environment")
	}
	if _, err := exec.LookPath("pdfinfo"); err != nil {
		t.Skip("poppler pdfinfo not installed in test environment")
	}

	tmp := t.TempDir()
	pdfPath := filepath.Join(tmp, "comic.pdf")
	cbzPath := filepath.Join(tmp, "comic.cbz")
	require.NoError(t, os.WriteFile(pdfPath, buildSingleImagePDF(t, 64, 96), 0o644))

	require.NoError(t, ConvertToCBZ(context.Background(), pdfPath, cbzPath))

	zr, err := zip.OpenReader(cbzPath)
	require.NoError(t, err)
	defer func() { _ = zr.Close() }()

	require.Len(t, zr.File, 1)
	assert.Equal(t, ".jpg", filepath.Ext(zr.File[0].Name))
	assert.Equal(t, zip.Store, zr.File[0].Method, "JPEG pages should use zip.Store to avoid wasting CPU")

	// Verify exact native image dimensions (64x96) proving lossless extraction without pdftoppm upscaling.
	rc, err := zr.File[0].Open()
	require.NoError(t, err)
	cfg, _, err := image.DecodeConfig(rc)
	_ = rc.Close()
	require.NoError(t, err)
	assert.Equal(t, 64, cfg.Width)
	assert.Equal(t, 96, cfg.Height)
}

func TestDetectArchiveFormatMagicBytesAndInPlaceRepack(t *testing.T) {
	tmp := t.TempDir()

	// 1. Misnamed RAR5 file with .cbz extension -> detected as "cbr".
	rar5AsCBZ := filepath.Join(tmp, "misnamed_rar5.cbz")
	require.NoError(t, os.WriteFile(rar5AsCBZ, []byte{'R', 'a', 'r', '!', 0x1a, 0x07, 0x01, 0x00, 0x00}, 0o644))
	assert.Equal(t, "cbr", DetectArchiveFormat(rar5AsCBZ))

	// 2. Misnamed RAR4 file with .cbz extension -> detected as "cbr".
	rar4AsCBZ := filepath.Join(tmp, "misnamed_rar4.cbz")
	require.NoError(t, os.WriteFile(rar4AsCBZ, []byte{'R', 'a', 'r', '!', 0x1a, 0x07, 0x00, 0x00}, 0o644))
	assert.Equal(t, "cbr", DetectArchiveFormat(rar4AsCBZ))

	// 3. Misnamed 7z file with .cbz extension -> detected as "cbr".
	sevenZAsCBZ := filepath.Join(tmp, "misnamed_7z.cbz")
	require.NoError(t, os.WriteFile(sevenZAsCBZ, []byte{'7', 'z', 0xbc, 0xaf, 0x27, 0x1c, 0x00, 0x04}, 0o644))
	assert.Equal(t, "cbr", DetectArchiveFormat(sevenZAsCBZ))

	// 4. Misnamed PDF file with .cbz extension -> detected as "pdf".
	pdfAsCBZ := filepath.Join(tmp, "misnamed_pdf.cbz")
	require.NoError(t, os.WriteFile(pdfAsCBZ, []byte("%PDF-1.7\n..."), 0o644))
	assert.Equal(t, "pdf", DetectArchiveFormat(pdfAsCBZ))

	// 5. Real ZIP file with .cbr extension -> detected as "cbz" and repacked cleanly into dstPath (even when src == dst).
	zipAsCBR := filepath.Join(tmp, "misnamed_zip.cbr")
	f, err := os.Create(zipAsCBR)
	require.NoError(t, err)
	zw := zip.NewWriter(f)
	w, err := zw.Create("001.jpg")
	require.NoError(t, err)
	_, err = w.Write([]byte("fake-jpeg"))
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	require.NoError(t, f.Close())

	assert.Equal(t, "cbz", DetectArchiveFormat(zipAsCBR))

	repacked := filepath.Join(tmp, "repacked.cbz")
	require.NoError(t, ConvertToCBZ(context.Background(), zipAsCBR, repacked))
	assert.Equal(t, "cbz", DetectArchiveFormat(repacked))

	// Also verify atomic in-place repack (srcPath == dstPath) preserves valid CBZ file!
	require.NoError(t, ConvertToCBZ(context.Background(), repacked, repacked))
	zr, err := zip.OpenReader(repacked)
	require.NoError(t, err)
	defer func() { _ = zr.Close() }()
	require.Len(t, zr.File, 1)
	assert.Equal(t, "001.jpg", zr.File[0].Name)
}
