package files_test

import (
	"archive/zip"
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/guttarr/guttarr/internal/database"
	"github.com/guttarr/guttarr/internal/files"
	"github.com/guttarr/guttarr/internal/library"
	"github.com/guttarr/guttarr/internal/metadata"
	"github.com/guttarr/guttarr/internal/rootfolder"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func makePNGBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.RGBA{R: 245, G: 158, B: 11, A: 255})
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, img))
	return buf.Bytes()
}

func createImageCBZ(t *testing.T, path string) {
	t.Helper()
	f, err := os.Create(path)
	require.NoError(t, err)
	zw := zip.NewWriter(f)

	entries := []struct {
		name string
		data []byte
	}{
		// Intentionally out of natural order + a __MACOSX junk entry + non-image entry.
		{"page10.png", makePNGBytes(t, 1600, 1000)}, // double page landscape (sorted 3rd -> idx 2)
		{"__MACOSX/._page1.png", []byte("junk")},
		{"notes.txt", []byte("not an image")},
		{"page1.png", makePNGBytes(t, 800, 1200)},  // cover portrait (sorted 1st -> idx 0)
		{"page2.png", makePNGBytes(t, 800, 1200)},  // story portrait (sorted 2nd -> idx 1)
	}
	for _, e := range entries {
		w, err := zw.Create(e.name)
		require.NoError(t, err)
		_, err = w.Write(e.data)
		require.NoError(t, err)
	}
	require.NoError(t, zw.Close())
	require.NoError(t, f.Close())
}

func TestInspectCBZPagesNaturalOrderAndDimensions(t *testing.T) {
	cbzPath := filepath.Join(t.TempDir(), "sample.cbz")
	createImageCBZ(t, cbzPath)

	count, pages, err := files.InspectCBZPages(cbzPath, true)
	require.NoError(t, err)
	assert.Equal(t, 3, count)
	require.Len(t, pages, 3)

	// Page 0: page1.png (cover, portrait)
	assert.Equal(t, 0, pages[0].Image)
	assert.Equal(t, "FrontCover", pages[0].Type)
	assert.False(t, pages[0].DoublePage)
	assert.Equal(t, 800, pages[0].ImageWidth)
	assert.Equal(t, 1200, pages[0].ImageHeight)
	assert.Greater(t, pages[0].ImageSize, int64(0))

	// Page 1: page2.png (story, portrait)
	assert.Equal(t, 1, pages[1].Image)
	assert.Empty(t, pages[1].Type)
	assert.False(t, pages[1].DoublePage)
	assert.Equal(t, 800, pages[1].ImageWidth)
	assert.Equal(t, 1200, pages[1].ImageHeight)

	// Page 2: page10.png (natural sort after page2, landscape -> DoublePage=true)
	assert.Equal(t, 2, pages[2].Image)
	assert.True(t, pages[2].DoublePage)
	assert.Equal(t, 1600, pages[2].ImageWidth)
	assert.Equal(t, 1000, pages[2].ImageHeight)
}

func TestComicInfoFullV21RoundTripAndXSDOrder(t *testing.T) {
	cbzPath := filepath.Join(t.TempDir(), "full.cbz")
	createImageCBZ(t, cbzPath)

	info := files.ComicInfo{
		Title:           "La catastrophe",
		Series:          "Aldébaran",
		Number:          "1",
		Count:           5,
		Volume:          1994,
		Summary:         "Issue-specific summary.",
		Notes:           "Tagged by Guttarr",
		Year:            1994,
		Month:           11,
		Day:             7,
		Writer:          "Leo",
		Penciller:       "Leo",
		Inker:           "Inker Name",
		Colorist:        "Leo, Scarlett",
		Letterer:        "Letterer Name",
		CoverArtist:     "Leo",
		Editor:          "Editor Name",
		Translator:      "Translator Name",
		Publisher:       "Dargaud",
		Imprint:         "Les Mondes d'Aldébaran",
		Genre:           "Science-Fiction, Aventure",
		Tags:            "Franco-Belge, Europe",
		Web:             "https://www.bedetheque.com/BD-Aldebaran-Tome-1-27141.html",
		PageCount:       3,
		LanguageISO:     "fr",
		Format:          "Special",
		Manga:           "No",
		Characters:      "Kim Keller, Marc Sorensen",
		Teams:           "Mantrisse Group",
		Locations:       "Aldébaran-4",
		StoryArc:        "Cycle d'Aldébaran",
		StoryArcNumber:  "1",
		SeriesGroup:     "Les Mondes d'Aldébaran",
		AgeRating:       "Everyone",
		CommunityRating: 4.35,
		GTIN:            "2205042718",
		Pages: &files.ComicPages{
			Pages: []files.ComicPageInfo{
				{Image: 0, Type: "FrontCover", ImageSize: 1024, ImageWidth: 800, ImageHeight: 1200},
				{Image: 1, DoublePage: true, ImageSize: 2048, ImageWidth: 1600, ImageHeight: 1000},
			},
		},
	}

	rawXML, err := files.MarshalComicInfoXML(info)
	require.NoError(t, err)
	xmlStr := string(rawXML)

	// Verify XSD element sequence ordering.
	expectedOrder := []string{
		"<Title>", "<Series>", "<Number>", "<Count>", "<Volume>",
		"<Summary>", "<Notes>", "<Year>", "<Month>", "<Day>",
		"<Writer>", "<Penciller>", "<Inker>", "<Colorist>", "<Letterer>", "<CoverArtist>", "<Editor>", "<Translator>",
		"<Publisher>", "<Imprint>", "<Genre>", "<Tags>", "<Web>",
		"<PageCount>", "<LanguageISO>", "<Format>", "<Manga>",
		"<Characters>", "<Teams>", "<Locations>", "<StoryArc>", "<StoryArcNumber>", "<SeriesGroup>", "<AgeRating>",
		"<Pages>", "<CommunityRating>", "<GTIN>",
	}
	prevIdx := -1
	for _, tag := range expectedOrder {
		idx := strings.Index(xmlStr, tag)
		require.Greaterf(t, idx, prevIdx, "expected %s after previous tag in ComicInfo.xml", tag)
		prevIdx = idx
	}

	// Embed into CBZ and read back.
	require.NoError(t, files.EmbedComicInfoInCBZ(cbzPath, info))
	got, err := files.ReadComicInfoFromCBZ(cbzPath)
	require.NoError(t, err)
	assert.Equal(t, 5, got.Count)
	assert.Equal(t, 1994, got.Volume)
	assert.Equal(t, "Issue-specific summary.", got.Summary)
	assert.Equal(t, "Leo, Scarlett", got.Colorist)
	assert.Equal(t, "Inker Name", got.Inker)
	assert.Equal(t, "Letterer Name", got.Letterer)
	assert.Equal(t, "Editor Name", got.Editor)
	assert.Equal(t, "Translator Name", got.Translator)
	assert.Equal(t, "Les Mondes d'Aldébaran", got.Imprint)
	assert.Equal(t, "Science-Fiction, Aventure", got.Genre)
	assert.Equal(t, "Franco-Belge, Europe", got.Tags)
	assert.Equal(t, "fr", got.LanguageISO)
	assert.Equal(t, "Special", got.Format)
	assert.Equal(t, "No", got.Manga)
	assert.Equal(t, "Kim Keller, Marc Sorensen", got.Characters)
	assert.Equal(t, "Mantrisse Group", got.Teams)
	assert.Equal(t, "Aldébaran-4", got.Locations)
	assert.Equal(t, "Cycle d'Aldébaran", got.StoryArc)
	assert.Equal(t, "Les Mondes d'Aldébaran", got.SeriesGroup)
	assert.Equal(t, "Everyone", got.AgeRating)
	assert.InDelta(t, 4.35, float64(got.CommunityRating), 0.001)
	assert.Equal(t, "2205042718", got.GTIN)
	require.NotNil(t, got.Pages)
	require.Len(t, got.Pages.Pages, 2)
	assert.Equal(t, "FrontCover", got.Pages.Pages[0].Type)
	assert.True(t, got.Pages.Pages[1].DoublePage)
}

type enrichedStubProvider struct {
	mediaType string
}

func (p enrichedStubProvider) ID() string          { return "bedetheque" }
func (p enrichedStubProvider) DisplayName() string { return "Bedetheque" }
func (p enrichedStubProvider) SearchSeries(_ context.Context, _ metadata.ProviderConfig, _ string) ([]metadata.SeriesSearchResult, error) {
	return nil, nil
}
func (p enrichedStubProvider) TestConnection(_ context.Context, _ metadata.ProviderConfig) (*metadata.TestResult, error) {
	return &metadata.TestResult{OK: true}, nil
}
func (p enrichedStubProvider) GetSeries(_ context.Context, _ metadata.ProviderConfig, id string) (*metadata.SeriesDetails, error) {
	mt := p.mediaType
	if mt == "" {
		mt = "bd"
	}
	return &metadata.SeriesDetails{
		Provider:        "bedetheque",
		ExternalID:      id,
		ExternalURL:     "https://www.bedetheque.com/serie-1805-BD-Aldebaran.html",
		Title:           "Aldébaran",
		Publisher:       "Dargaud",
		Imprint:         "Les Mondes d'Aldébaran",
		Status:          "ended",
		StartYear:       1994,
		Synopsis:        "Series-level synopsis fallback.",
		MediaType:       mt,
		LanguageISO:     "fr",
		Genres:          "Science-Fiction, Aventure",
		Tags:            "Europe",
		AgeRating:       "Everyone",
		SeriesGroup:     "Les Mondes d'Aldébaran",
		CommunityRating: 4.3,
		Issues: []metadata.IssueMetadata{
			{
				ExternalID:      "27141",
				ExternalURL:     "https://www.bedetheque.com/BD-Aldebaran-Tome-1-27141.html",
				Number:          "1",
				SortOrder:       1,
				IssueType:       "volume",
				Title:           "La catastrophe",
				Summary:         "Issue 1 custom summary.",
				ReleaseDate:     "1994-11-07",
				ISBN:            "2205042718",
				Writers:         "Leo",
				Artists:         "Leo",
				Colorists:       "Leo, Scarlett",
				CoverArtists:    "Leo",
				StoryArc:        "Cycle d'Aldébaran",
				CommunityRating: 4.5,
			},
			{
				ExternalID:  "27142",
				Number:      "2",
				SortOrder:   2,
				IssueType:   "volume",
				Title:       "La blonde",
				ReleaseDate: "1995-09-01",
			},
			{
				ExternalID:  "68112",
				ExternalURL: "https://www.bedetheque.com/BD-Aldebaran-INT-68112.html",
				Number:      "INT",
				SortOrder:   1,
				IssueType:   "omnibus",
				Title:       "Intégrale",
				ReleaseDate: "2007-11-15",
			},
		},
	}, nil
}

func TestSyncSeriesMetadataFullV21AndPagesOption(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "v21.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	rootDir := t.TempDir()
	seriesDir := filepath.Join(rootDir, "Aldebaran")
	require.NoError(t, os.MkdirAll(seriesDir, 0o750))
	tome1Path := filepath.Join(seriesDir, "Aldebaran T01.cbz")
	tome2Path := filepath.Join(seriesDir, "Aldebaran T02.cbz")
	intPath := filepath.Join(seriesDir, "Aldebaran INT.cbz")
	createImageCBZ(t, tome1Path)
	createImageCBZ(t, tome2Path)
	createImageCBZ(t, intPath)

	rfSvc := rootfolder.NewService(db)
	rf, err := rfSvc.Create(ctx, rootfolder.CreateInput{
		Name:      "BDs",
		Path:      rootDir,
		MediaType: "bd",
	})
	require.NoError(t, err)

	metaMgr := metadata.NewManager(db, nil)
	metaMgr.Register(enrichedStubProvider{mediaType: "bd"})
	libSvc := library.NewService(db, metaMgr)

	sr, err := libSvc.AddSeries(ctx, library.AddSeriesInput{
		RootFolderID:  rf.ID,
		FolderName:    "Aldebaran",
		Provider:      "bedetheque",
		ExternalID:    "1805",
		MonitorPolicy: "all",
	})
	require.NoError(t, err)

	fileSvc := files.NewService(db)
	syncRes, err := fileSvc.SyncSeriesMetadata(ctx, sr.ID)
	require.NoError(t, err)
	assert.Equal(t, 3, syncRes.Processed)

	// Verify Tome 1 ComicInfo.xml (regular issue, own summary, own Web URL, Count=2 excluding omnibus).
	ci1, err := files.ReadComicInfoFromCBZ(tome1Path)
	require.NoError(t, err)
	assert.Equal(t, 2, ci1.Count, "Count should count only regular issues (exclude omnibus)")
	assert.Equal(t, 1994, ci1.Volume)
	assert.Equal(t, "https://www.bedetheque.com/BD-Aldebaran-Tome-1-27141.html", ci1.Web)
	assert.Equal(t, 3, ci1.PageCount)
	assert.Equal(t, "fr", ci1.LanguageISO)
	assert.Empty(t, ci1.Format)
	assert.Equal(t, "No", ci1.Manga)
	assert.Equal(t, "Issue 1 custom summary.", ci1.Summary)
	assert.Equal(t, "Leo, Scarlett", ci1.Colorist)
	assert.Equal(t, "Les Mondes d'Aldébaran", ci1.Imprint)
	assert.Equal(t, "Science-Fiction, Aventure", ci1.Genre)
	assert.Equal(t, "Europe", ci1.Tags)
	assert.Equal(t, "Everyone", ci1.AgeRating)
	assert.Equal(t, "Cycle d'Aldébaran", ci1.StoryArc)
	assert.Equal(t, "Les Mondes d'Aldébaran", ci1.SeriesGroup)
	assert.InDelta(t, 4.5, float64(ci1.CommunityRating), 0.001)
	assert.Nil(t, ci1.Pages, "Pages index disabled by default")

	// Verify Tome 2 falls back to series synopsis & series external URL & series rating.
	ci2, err := files.ReadComicInfoFromCBZ(tome2Path)
	require.NoError(t, err)
	assert.Equal(t, "Series-level synopsis fallback.", ci2.Summary)
	assert.Equal(t, "https://www.bedetheque.com/serie-1805-BD-Aldebaran.html", ci2.Web)
	assert.InDelta(t, 4.3, float64(ci2.CommunityRating), 0.001)

	// Verify Omnibus gets Format="Omnibus".
	ciInt, err := files.ReadComicInfoFromCBZ(intPath)
	require.NoError(t, err)
	assert.Equal(t, "Omnibus", ciInt.Format)

	// Enable EmbedComicInfoPages setting -> PreviewRename marks files out of date, re-sync writes <Pages>.
	cfg, err := fileSvc.GetSettings(ctx)
	require.NoError(t, err)
	cfg.EmbedComicInfoPages = true
	_, err = fileSvc.UpdateSettings(ctx, *cfg)
	require.NoError(t, err)

	preview, err := fileSvc.PreviewRename(ctx, sr.ID)
	require.NoError(t, err)
	require.Len(t, preview, 3)
	assert.False(t, preview[0].ComicInfoSynced)

	syncRes2, err := fileSvc.SyncSeriesMetadata(ctx, sr.ID)
	require.NoError(t, err)
	assert.Equal(t, 3, syncRes2.Processed)

	ci1Pages, err := files.ReadComicInfoFromCBZ(tome1Path)
	require.NoError(t, err)
	require.NotNil(t, ci1Pages.Pages)
	require.Len(t, ci1Pages.Pages.Pages, 3)
	assert.Equal(t, "FrontCover", ci1Pages.Pages.Pages[0].Type)
	assert.True(t, ci1Pages.Pages.Pages[2].DoublePage)

	// Override LanguageISO on series to "en" -> re-sync updates LanguageISO.
	en := "en"
	_, err = libSvc.UpdateSeriesMonitoring(ctx, sr.ID, library.UpdateSeriesMonitoringInput{LanguageISO: &en})
	require.NoError(t, err)

	syncRes3, err := fileSvc.SyncSeriesMetadata(ctx, sr.ID)
	require.NoError(t, err)
	assert.Equal(t, 3, syncRes3.Processed)

	ci1En, err := files.ReadComicInfoFromCBZ(tome1Path)
	require.NoError(t, err)
	assert.Equal(t, "en", ci1En.LanguageISO)

	// Verify Manga media_type produces Manga="YesAndRightToLeft".
	mangaDir := t.TempDir()
	opDir := filepath.Join(mangaDir, "One Piece")
	require.NoError(t, os.MkdirAll(opDir, 0o750))
	opFile := filepath.Join(opDir, "One Piece T01.cbz")
	createImageCBZ(t, opFile)

	rfManga, err := rfSvc.Create(ctx, rootfolder.CreateInput{
		Name:      "Mangas",
		Path:      mangaDir,
		MediaType: "manga",
	})
	require.NoError(t, err)
	metaMgr.Register(enrichedStubProvider{mediaType: "manga"})
	srManga, err := libSvc.AddSeries(ctx, library.AddSeriesInput{
		RootFolderID:  rfManga.ID,
		FolderName:    "One Piece",
		Provider:      "bedetheque",
		ExternalID:    "9999",
		MediaType:     "manga",
		MonitorPolicy: "all",
	})
	require.NoError(t, err)
	_, err = fileSvc.SyncSeriesMetadata(ctx, srManga.ID)
	require.NoError(t, err)

	ciManga, err := files.ReadComicInfoFromCBZ(opFile)
	require.NoError(t, err)
	assert.Equal(t, "YesAndRightToLeft", ciManga.Manga)
}
