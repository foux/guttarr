package notify

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	colorAmber   = 16098851 // #F59E0B — Grab
	colorEmerald = 1096065  // #10B981 — Import
	colorSky     = 3718648  // #38BDF8 — New Issue
	colorRed     = 15680580 // #EF4444 — Error
	colorViolet  = 9133302  // #8B5CF6 — Test
)

type discordField struct {
	Name   string `json:"name"`
	Value  string `json:"value"`
	Inline bool   `json:"inline,omitempty"`
}

// FormatIssueLabel converts an issue type and number into a compact display label (e.g. T00, HS02, INT01).
func FormatIssueLabel(issueType, number string) string {
	num := strings.TrimSpace(number)
	t := strings.ToLower(strings.TrimSpace(issueType))
	if t == "oneshot" && (num == "" || num == "0" || num == "1") {
		return "One-Shot"
	}
	if num == "" {
		return ""
	}
	padded := padIssueNumber(num)
	switch t {
	case "special":
		return "HS" + padded
	case "omnibus":
		return "INT" + padded
	case "issue":
		return "#" + num
	default:
		return "T" + padded
	}
}

func padIssueNumber(num string) string {
	if n, err := strconv.Atoi(num); err == nil && n >= 0 && n < 10 {
		return fmt.Sprintf("0%d", n)
	}
	return num
}

// FormatBytesIEC formats a byte count using binary IEC units (KiB, MiB, GiB).
func FormatBytesIEC(bytes int64) string {
	if bytes <= 0 {
		return ""
	}
	const unit = 1024.0
	f := float64(bytes)
	switch {
	case f >= unit*unit*unit:
		return fmt.Sprintf("%.2f GiB", f/(unit*unit*unit))
	case f >= unit*unit:
		return fmt.Sprintf("%.1f MiB", f/(unit*unit))
	case f >= unit:
		return fmt.Sprintf("%.1f KiB", f/unit)
	default:
		return fmt.Sprintf("%d B", bytes)
	}
}

// FormatProviderName converts an internal provider ID to a clean display label.
func FormatProviderName(provider string) string {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "bedetheque":
		return "Bedetheque"
	case "comicvine":
		return "Comic Vine"
	case "metron":
		return "Metron"
	case "anilist":
		return "AniList"
	case "mangadex":
		return "MangaDex"
	case "":
		return ""
	default:
		return provider
	}
}

func safeExternalURL(raw string) string {
	u := strings.TrimSpace(raw)
	if u == "" {
		return ""
	}
	lower := strings.ToLower(u)
	if !strings.HasPrefix(lower, "https://") && !strings.HasPrefix(lower, "http://") {
		return ""
	}
	return u
}

func providerLinkURL(ev Event) string {
	if u := safeExternalURL(ev.IssueExternalURL); u != "" {
		return u
	}
	return safeExternalURL(ev.SeriesExternalURL)
}

var (
	mdLinkLabelReplacer = strings.NewReplacer(`\`, `\\`, `[`, `\[`, `]`, `\]`)
	mdLinkURLReplacer   = strings.NewReplacer(" ", "%20", "(", "%28", ")", "%29", "<", "%3C", ">", "%3E")
)

func escapeMarkdownLinkLabel(s string) string {
	return mdLinkLabelReplacer.Replace(s)
}

func escapeMarkdownLinkURL(u string) string {
	return mdLinkURLReplacer.Replace(u)
}

func formatProviderLink(provider, rawURL string) string {
	u := safeExternalURL(rawURL)
	if u == "" {
		return ""
	}
	label := FormatProviderName(provider)
	if label == "" {
		label = "Metadata"
	}
	return fmt.Sprintf("[%s](%s)", escapeMarkdownLinkLabel(label), escapeMarkdownLinkURL(u))
}

func combineAuthors(writers, artists string) string {
	seen := make(map[string]bool)
	var out []string
	for _, raw := range []string{writers, artists} {
		for _, part := range strings.Split(raw, ",") {
			name := strings.TrimSpace(part)
			if name == "" {
				continue
			}
			key := strings.ToLower(name)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, name)
		}
	}
	return strings.Join(out, ", ")
}

func joinDisplayPath(folder, relPath string) string {
	rel := strings.TrimPrefix(strings.ReplaceAll(strings.TrimSpace(relPath), "\\", "/"), "/")
	f := strings.Trim(strings.ReplaceAll(strings.TrimSpace(folder), "\\", "/"), "/")
	if rel == "" {
		return ""
	}
	if f == "" || strings.HasPrefix(rel, f+"/") {
		return rel
	}
	return f + "/" + rel
}

func formatFormatTransition(srcFmt, dstFmt string) string {
	src := strings.ToUpper(strings.TrimPrefix(strings.TrimSpace(srcFmt), "."))
	dst := strings.ToUpper(strings.TrimPrefix(strings.TrimSpace(dstFmt), "."))
	if dst == "" {
		return src
	}
	if src != "" && src != dst {
		return src + " → " + dst
	}
	return dst
}

func formatImportStatus(hardlinked, synced *bool) string {
	var parts []string
	if hardlinked != nil {
		if *hardlinked {
			parts = append(parts, "Hardlink")
		} else {
			parts = append(parts, "Copy")
		}
	}
	if synced != nil && *synced {
		parts = append(parts, "ComicInfo")
	}
	return strings.Join(parts, " · ")
}

func formatProtocol(proto string) string {
	switch strings.ToLower(strings.TrimSpace(proto)) {
	case "torrent":
		return "Torrent"
	case "usenet":
		return "Usenet"
	case "ddl":
		return "Direct"
	case "ed2k":
		return "eD2k (eMule)"
	default:
		return strings.TrimSpace(proto)
	}
}

func coverStyleLabel(style string) string {
	switch normalizeCoverStyleOrDefault(style) {
	case CoverStyleLarge:
		return "Large Cover"
	case CoverStyleNone:
		return "None"
	default:
		return "Thumbnail"
	}
}

func activeTriggersLabel(ch Channel) string {
	var parts []string
	if ch.OnGrab {
		parts = append(parts, "Grab")
	}
	if ch.OnImport {
		parts = append(parts, "Import")
	}
	if ch.OnNewIssue {
		parts = append(parts, "New Issue")
	}
	if ch.OnError {
		parts = append(parts, "Error")
	}
	if len(parts) == 0 {
		return "None"
	}
	return strings.Join(parts, ", ")
}

func codeBlock(s string) string {
	safe := strings.ReplaceAll(strings.TrimSpace(s), "```", "'''")
	if safe == "" {
		return ""
	}
	return "```\n" + truncate(safe, 990) + "\n```"
}

func truncate(s string, max int) string {
	if max <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	runes := []rune(s)
	if max == 1 {
		return "…"
	}
	return string(runes[:max-1]) + "…"
}

func eventColor(t EventType) int {
	switch t {
	case EventImport:
		return colorEmerald
	case EventNewIssue:
		return colorSky
	case EventError:
		return colorRed
	case EventTest:
		return colorViolet
	default:
		return colorAmber
	}
}

func eventAuthorLabel(ev Event) string {
	switch ev.Type {
	case EventGrab:
		if ev.GrabSource == "RSS Sync" {
			return "RSS Release Grabbed"
		}
		return "Release Grabbed"
	case EventImport:
		if len(ev.Files) > 1 {
			return fmt.Sprintf("Pack Imported (%d issues)", len(ev.Files))
		}
		if len(ev.IssueIDs) > 1 {
			return fmt.Sprintf("Pack Imported (%d issues)", len(ev.IssueIDs))
		}
		return "Issue Imported"
	case EventNewIssue:
		if len(ev.AddedIssues) == 1 {
			return "New Issue Discovered"
		}
		if len(ev.AddedIssues) > 1 {
			return "New Issues Discovered"
		}
		return "New Issue Discovered"
	case EventError:
		return "Task Failed"
	case EventTest:
		return "Test Notification"
	default:
		if ev.Title != "" {
			return ev.Title
		}
		return "Guttarr Notification"
	}
}

func eventEmbedTitle(ev Event) string {
	if ev.Type == EventError {
		if ev.TaskName != "" {
			return truncate(ev.TaskName, 256)
		}
		if ev.TaskID != "" {
			return truncate(ev.TaskID, 256)
		}
		if ev.Title != "" {
			return truncate(ev.Title, 256)
		}
		return "Scheduled Task Failed"
	}
	if ev.Type == EventTest {
		if ev.Title != "" {
			return truncate(ev.Title, 256)
		}
		return "Guttarr Webhook Connected"
	}
	if ev.SeriesTitle != "" {
		if ev.IssueLabel != "" && ev.Type != EventNewIssue {
			return truncate(ev.SeriesTitle+" — "+ev.IssueLabel, 256)
		}
		return truncate(ev.SeriesTitle, 256)
	}
	if ev.Title != "" {
		return truncate(ev.Title, 256)
	}
	return eventAuthorLabel(ev)
}

func eventSummaryMessage(ev Event) string {
	if strings.TrimSpace(ev.Message) != "" {
		return ev.Message
	}
	title := eventEmbedTitle(ev)
	switch ev.Type {
	case EventGrab:
		subject := title
		if ev.SeriesTitle == "" && strings.TrimSpace(ev.ReleaseTitle) != "" {
			subject = strings.TrimSpace(ev.ReleaseTitle)
		}
		if ev.DownloadClient != "" {
			return fmt.Sprintf("%s sent to %s.", subject, ev.DownloadClient)
		}
		return subject + " grabbed."
	case EventImport:
		if len(ev.Files) > 1 {
			return fmt.Sprintf("%s imported into library (%d files).", title, len(ev.Files))
		}
		return fmt.Sprintf("%s imported into library.", title)
	case EventNewIssue:
		if len(ev.AddedIssues) > 0 {
			return fmt.Sprintf("%s: %d new issue(s) discovered.", title, len(ev.AddedIssues))
		}
		return title + ": new issue discovered."
	case EventError:
		if ev.ErrorMsg != "" {
			return ev.ErrorMsg
		}
		return title + " failed."
	default:
		return title
	}
}

func buildDiscordFields(ev Event) []discordField {
	var fields []discordField
	add := func(name, value string, inline bool) {
		v := strings.TrimSpace(value)
		if v == "" {
			return
		}
		fields = append(fields, discordField{
			Name:   name,
			Value:  truncate(v, 1024),
			Inline: inline,
		})
	}

	switch ev.Type {
	case EventGrab:
		add("Issue", ev.IssueTitle, false)
		add("Client", ev.DownloadClient, true)
		add("Indexer", ev.Indexer, true)
		add("Protocol", formatProtocol(ev.Protocol), true)
		add("Source", ev.GrabSource, true)
		add("Size", FormatBytesIEC(ev.SizeBytes), true)
		add("Publisher", ev.Publisher, true)
		add("Provider", formatProviderLink(ev.Provider, providerLinkURL(ev)), true)
		if ev.ReleaseTitle != "" {
			add("Release", codeBlock(ev.ReleaseTitle), false)
		}

	case EventImport:
		isPack := len(ev.Files) > 1 || len(ev.IssueIDs) > 1
		if !isPack {
			add("Issue", ev.IssueTitle, false)
			add("Publisher", ev.Publisher, true)
			add("Release Date", ev.ReleaseDate, true)
			add("Library", ev.Library, true)
			add("Size", FormatBytesIEC(ev.SizeBytes), true)
			add("Format", formatFormatTransition(ev.SourceFormat, ev.Format), true)
			add("Import", formatImportStatus(ev.Hardlinked, ev.ComicInfoSynced), true)
			add("Authors", ev.Authors, true)
			add("Indexer", ev.Indexer, true)
			add("Provider", formatProviderLink(ev.Provider, providerLinkURL(ev)), true)
			add("Release", ev.ReleaseTitle, false)
			if ev.FilePath != "" {
				add("Filename", codeBlock(ev.FilePath), false)
			}
		} else {
			add("Publisher", ev.Publisher, true)
			add("Library", ev.Library, true)
			add("Total Size", FormatBytesIEC(ev.SizeBytes), true)
			add("Format", formatFormatTransition(ev.SourceFormat, ev.Format), true)
			add("Import", formatImportStatus(ev.Hardlinked, ev.ComicInfoSynced), true)
			add("Indexer", ev.Indexer, true)
			add("Provider", formatProviderLink(ev.Provider, providerLinkURL(ev)), true)
			if ev.ReleaseTitle != "" {
				add("Release", ev.ReleaseTitle, false)
			}
			if len(ev.Files) > 0 {
				add(fmt.Sprintf("Files (%d)", len(ev.Files)), codeBlock(formatFileList(ev.Files, 8)), false)
			}
		}

	case EventNewIssue:
		providerVal := formatProviderLink(ev.Provider, providerLinkURL(ev))
		if providerVal == "" {
			providerVal = FormatProviderName(ev.Provider)
		}
		add("Provider", providerVal, true)
		add("Publisher", ev.Publisher, true)
		add("Library", ev.Library, true)
		if len(ev.AddedIssues) > 0 {
			const maxFieldRunes = 1024
			const maxItems = 10
			var lines []string
			usedRunes := 0
			total := len(ev.AddedIssues)
			shown := 0
			for i, iss := range ev.AddedIssues {
				if i >= maxItems {
					break
				}
				lbl := FormatIssueLabel(iss.IssueType, iss.Number)
				issURL := safeExternalURL(iss.ExternalURL)
				var line string
				switch {
				case iss.Title != "" && issURL != "":
					line = fmt.Sprintf("• `%s` [%s](%s)", lbl, escapeMarkdownLinkLabel(iss.Title), escapeMarkdownLinkURL(issURL))
				case iss.Title != "":
					line = fmt.Sprintf("• `%s` %s", lbl, iss.Title)
				case issURL != "":
					line = fmt.Sprintf("• [%s](%s)", escapeMarkdownLinkLabel(lbl), escapeMarkdownLinkURL(issURL))
				default:
					line = fmt.Sprintf("• `%s`", lbl)
				}
				if iss.ReleaseDate != "" {
					line += fmt.Sprintf(" *(%s)*", iss.ReleaseDate)
				}

				sep := 0
				if len(lines) > 0 {
					sep = 1 // newline
				}
				lineRunes := utf8.RuneCountInString(line)
				remainingAfter := total - (i + 1)
				reserve := 0
				if remainingAfter > 0 {
					moreLine := fmt.Sprintf("• *… +%d more*", remainingAfter)
					reserve = 1 + utf8.RuneCountInString(moreLine)
				}
				if usedRunes+sep+lineRunes+reserve > maxFieldRunes {
					break
				}
				lines = append(lines, line)
				usedRunes += sep + lineRunes
				shown = i + 1
			}
			if shown < total {
				lines = append(lines, fmt.Sprintf("• *… +%d more*", total-shown))
			}
			add(fmt.Sprintf("Added Issues (%d)", total), strings.Join(lines, "\n"), false)
		}

	case EventError:
		add("Task ID", ev.TaskID, true)
		if ev.TaskID != "" {
			add("Severity", "Error", true)
		}
		errBody := ev.ErrorMsg
		if errBody == "" {
			errBody = ev.Message
		}
		if errBody != "" {
			add("Details", codeBlock(errBody), false)
		}

	case EventTest:
		add("Channel", ev.TestChannelName, true)
		add("Cover Style", ev.TestCoverStyle, true)
		add("Triggers", ev.TestTriggers, true)
	}

	return fields
}

func formatFileList(files []string, maxLines int) string {
	if len(files) <= maxLines {
		return strings.Join(files, "\n")
	}
	shown := append([]string(nil), files[:maxLines]...)
	shown = append(shown, fmt.Sprintf("… +%d more", len(files)-maxLines))
	return strings.Join(shown, "\n")
}

func buildDiscordPayload(ch Channel, ev Event, coverAttachmentRef string) map[string]any {
	username := ch.Username
	if username == "" {
		username = "Guttarr"
	}
	avatarURL := ch.AvatarURL
	if avatarURL == "" {
		avatarURL = DefaultDiscordAvatarURL
	}

	authorName := truncate(eventAuthorLabel(ev), 256)
	embedTitle := eventEmbedTitle(ev)
	footerText := "Guttarr"
	if prov := FormatProviderName(ev.Provider); prov != "" {
		footerText += " · " + prov
	} else if ev.Type == EventTest {
		footerText += " · Test"
	}
	footerText = truncate(footerText, 2048)

	fields := buildDiscordFields(ev)
	var description string
	if ev.Type == EventTest || len(fields) == 0 {
		if desc := strings.TrimSpace(ev.Message); desc != "" {
			description = truncate(desc, 4096)
		}
	}

	// Enforce Discord's 6000-character aggregate embed limit across author, title, description, footer, and fields.
	const discordEmbedMaxChars = 6000
	remaining := discordEmbedMaxChars -
		utf8.RuneCountInString(authorName) -
		utf8.RuneCountInString(embedTitle) -
		utf8.RuneCountInString(footerText)
	if remaining < 0 {
		remaining = 0
	}
	if description != "" {
		description = truncate(description, remaining)
		remaining -= utf8.RuneCountInString(description)
	}
	if len(fields) > 0 {
		trimmed := make([]discordField, 0, len(fields))
		for _, f := range fields {
			nameLen := utf8.RuneCountInString(f.Name)
			if remaining <= nameLen {
				break
			}
			valBudget := remaining - nameLen
			val := f.Value
			if utf8.RuneCountInString(val) > valBudget {
				if strings.HasPrefix(val, "```\n") && strings.HasSuffix(val, "\n```") {
					innerBudget := valBudget - 8 // "```\n" + "\n```"
					if innerBudget < 4 {
						break
					}
					inner := strings.TrimSuffix(strings.TrimPrefix(val, "```\n"), "\n```")
					val = "```\n" + truncate(inner, innerBudget) + "\n```"
				} else {
					val = truncate(val, valBudget)
				}
			}
			f.Value = val
			remaining -= nameLen + utf8.RuneCountInString(f.Value)
			trimmed = append(trimmed, f)
		}
		fields = trimmed
	}

	embed := map[string]any{
		"author": map[string]any{
			"name":     authorName,
			"icon_url": avatarURL,
		},
		"title":     embedTitle,
		"color":     eventColor(ev.Type),
		"timestamp": time.Now().UTC().Format(time.RFC3339),
	}

	if ev.SeriesURL != "" {
		embed["url"] = ev.SeriesURL
	}
	if description != "" {
		embed["description"] = description
	}
	if len(fields) > 0 {
		embed["fields"] = fields
	}

	// Cover image placement according to channel CoverStyle.
	coverRef := coverAttachmentRef
	if coverRef == "" {
		coverRef = ev.CoverURL
	}
	if coverRef != "" {
		switch normalizeCoverStyleOrDefault(ch.CoverStyle) {
		case CoverStyleThumbnail:
			embed["thumbnail"] = map[string]any{"url": coverRef}
		case CoverStyleLarge:
			embed["image"] = map[string]any{"url": coverRef}
		}
	}

	embed["footer"] = map[string]any{"text": footerText}

	return map[string]any{
		"username":   username,
		"avatar_url": avatarURL,
		"embeds":     []map[string]any{embed},
	}
}

func buildGotifyPayload(ev Event) map[string]any {
	title := eventAuthorLabel(ev)
	if ev.SeriesTitle != "" {
		title += " — " + eventEmbedTitle(ev)
	} else if ev.Title != "" && ev.Title != title {
		title = ev.Title
	}

	var lines []string
	switch ev.Type {
	case EventGrab:
		if ev.IssueTitle != "" {
			lines = append(lines, fmt.Sprintf("**Issue:** %s", ev.IssueTitle))
		}
		var meta []string
		if ev.DownloadClient != "" {
			meta = append(meta, "**Client:** "+ev.DownloadClient)
		}
		if ev.Indexer != "" {
			meta = append(meta, "**Indexer:** "+ev.Indexer)
		}
		if ev.Protocol != "" {
			meta = append(meta, "**Protocol:** "+formatProtocol(ev.Protocol))
		}
		if len(meta) > 0 {
			lines = append(lines, strings.Join(meta, " · "))
		}
		if sz := FormatBytesIEC(ev.SizeBytes); sz != "" {
			lines = append(lines, fmt.Sprintf("**Size:** %s", sz))
		}
		if ev.ReleaseTitle != "" {
			lines = append(lines, fmt.Sprintf("**Release:** `%s`", ev.ReleaseTitle))
		}
		if link := formatProviderLink(ev.Provider, providerLinkURL(ev)); link != "" {
			lines = append(lines, fmt.Sprintf("**Provider:** %s", link))
		}

	case EventImport:
		if ev.IssueTitle != "" {
			lines = append(lines, fmt.Sprintf("**Issue:** %s", ev.IssueTitle))
		}
		var pub []string
		if ev.Publisher != "" {
			pub = append(pub, "**Publisher:** "+ev.Publisher)
		}
		if ev.ReleaseDate != "" {
			pub = append(pub, "**Release:** "+ev.ReleaseDate)
		}
		if len(pub) > 0 {
			lines = append(lines, strings.Join(pub, " · "))
		}
		if ev.Library != "" {
			lines = append(lines, fmt.Sprintf("**Library:** %s", ev.Library))
		}
		var fileMeta []string
		if sz := FormatBytesIEC(ev.SizeBytes); sz != "" {
			fileMeta = append(fileMeta, sz)
		}
		if f := formatFormatTransition(ev.SourceFormat, ev.Format); f != "" {
			fileMeta = append(fileMeta, f)
		}
		if st := formatImportStatus(ev.Hardlinked, ev.ComicInfoSynced); st != "" {
			fileMeta = append(fileMeta, st)
		}
		if len(fileMeta) > 0 {
			lines = append(lines, "**File:** "+strings.Join(fileMeta, " · "))
		}
		if ev.Indexer != "" {
			lines = append(lines, fmt.Sprintf("**Indexer:** %s", ev.Indexer))
		}
		if len(ev.Files) > 1 {
			lines = append(lines, fmt.Sprintf("**Files (%d):**\n```\n%s\n```", len(ev.Files), formatFileList(ev.Files, 8)))
		} else if ev.FilePath != "" {
			lines = append(lines, fmt.Sprintf("**Path:** `%s`", ev.FilePath))
		}
		if link := formatProviderLink(ev.Provider, providerLinkURL(ev)); link != "" {
			lines = append(lines, fmt.Sprintf("**Provider:** %s", link))
		}

	case EventNewIssue:
		if link := formatProviderLink(ev.Provider, providerLinkURL(ev)); link != "" {
			lines = append(lines, fmt.Sprintf("**Provider:** %s", link))
		}
		if ev.Library != "" {
			lines = append(lines, fmt.Sprintf("**Library:** %s", ev.Library))
		}
		for _, iss := range ev.AddedIssues {
			lbl := FormatIssueLabel(iss.IssueType, iss.Number)
			issURL := safeExternalURL(iss.ExternalURL)
			var line string
			switch {
			case iss.Title != "" && issURL != "":
				line = fmt.Sprintf("- `%s` [%s](%s)", lbl, escapeMarkdownLinkLabel(iss.Title), escapeMarkdownLinkURL(issURL))
			case iss.Title != "":
				line = fmt.Sprintf("- `%s` %s", lbl, iss.Title)
			case issURL != "":
				line = fmt.Sprintf("- [%s](%s)", escapeMarkdownLinkLabel(lbl), escapeMarkdownLinkURL(issURL))
			default:
				line = fmt.Sprintf("- `%s`", lbl)
			}
			if iss.ReleaseDate != "" {
				line += fmt.Sprintf(" (%s)", iss.ReleaseDate)
			}
			lines = append(lines, strings.TrimSpace(line))
		}

	case EventError:
		if ev.TaskID != "" {
			lines = append(lines, fmt.Sprintf("**Task:** `%s`", ev.TaskID))
		}
		if ev.ErrorMsg != "" {
			lines = append(lines, fmt.Sprintf("```\n%s\n```", ev.ErrorMsg))
		}
	}

	body := strings.Join(lines, "\n\n")
	if body == "" {
		body = eventSummaryMessage(ev)
	}

	priority := 5
	if ev.Type == EventError {
		priority = 8
	}

	return map[string]any{
		"title":    title,
		"message":  body,
		"priority": priority,
		"extras": map[string]any{
			"client::display": map[string]any{
				"contentType": "text/markdown",
			},
		},
	}
}

func buildWebhookPayload(ev Event) map[string]any {
	out := map[string]any{
		"event":     string(ev.Type),
		"title":     eventEmbedTitle(ev),
		"message":   eventSummaryMessage(ev),
		"timestamp": time.Now().UTC().Format(time.RFC3339),
	}

	if ev.SeriesID != "" || ev.SeriesTitle != "" {
		seriesObj := map[string]any{}
		if ev.SeriesID != "" {
			seriesObj["id"] = ev.SeriesID
		}
		if ev.SeriesTitle != "" {
			seriesObj["title"] = ev.SeriesTitle
		}
		if ev.Publisher != "" {
			seriesObj["publisher"] = ev.Publisher
		}
		if ev.Provider != "" {
			seriesObj["provider"] = ev.Provider
		}
		if ev.Library != "" {
			seriesObj["library"] = ev.Library
		}
		if ev.CoverURL != "" {
			seriesObj["cover_url"] = ev.CoverURL
		}
		if ev.SeriesURL != "" {
			seriesObj["url"] = ev.SeriesURL
		}
		if extURL := safeExternalURL(ev.SeriesExternalURL); extURL != "" {
			seriesObj["external_url"] = extURL
		}
		out["series"] = seriesObj
	}

	if ev.IssueID != "" || ev.IssueNumber != "" || ev.IssueLabel != "" || ev.IssueTitle != "" {
		issueObj := map[string]any{}
		if ev.IssueID != "" {
			issueObj["id"] = ev.IssueID
		}
		if ev.IssueNumber != "" {
			issueObj["number"] = ev.IssueNumber
		}
		if ev.IssueType != "" {
			issueObj["type"] = ev.IssueType
		}
		if ev.IssueLabel != "" {
			issueObj["label"] = ev.IssueLabel
		}
		if ev.IssueTitle != "" {
			issueObj["title"] = ev.IssueTitle
		}
		if ev.ReleaseDate != "" {
			issueObj["release_date"] = ev.ReleaseDate
		}
		if ev.Authors != "" {
			issueObj["authors"] = ev.Authors
		}
		if extURL := safeExternalURL(ev.IssueExternalURL); extURL != "" {
			issueObj["external_url"] = extURL
		}
		out["issue"] = issueObj
	}

	if ev.ReleaseTitle != "" || ev.Indexer != "" || ev.DownloadClient != "" {
		relObj := map[string]any{}
		if ev.ReleaseTitle != "" {
			relObj["title"] = ev.ReleaseTitle
		}
		if ev.DownloadClient != "" {
			relObj["download_client"] = ev.DownloadClient
		}
		if ev.Indexer != "" {
			relObj["indexer"] = ev.Indexer
		}
		if ev.Protocol != "" {
			relObj["protocol"] = ev.Protocol
		}
		if ev.GrabSource != "" {
			relObj["source"] = ev.GrabSource
		}
		if ev.SizeBytes > 0 {
			relObj["size_bytes"] = ev.SizeBytes
		}
		out["release"] = relObj
	}

	if ev.FilePath != "" || len(ev.Files) > 0 || ev.Format != "" {
		fileObj := map[string]any{}
		if ev.FilePath != "" {
			fileObj["relative_path"] = ev.FilePath
		}
		if len(ev.Files) > 0 {
			fileObj["files"] = ev.Files
		}
		if ev.SizeBytes > 0 {
			fileObj["size_bytes"] = ev.SizeBytes
		}
		if ev.Format != "" {
			fileObj["format"] = ev.Format
		}
		if ev.SourceFormat != "" {
			fileObj["source_format"] = ev.SourceFormat
		}
		if ev.Hardlinked != nil {
			fileObj["hardlinked"] = *ev.Hardlinked
		}
		if ev.ComicInfoSynced != nil {
			fileObj["comicinfo_synced"] = *ev.ComicInfoSynced
		}
		out["file"] = fileObj
	}

	if len(ev.AddedIssues) > 0 {
		out["added_issues"] = ev.AddedIssues
	}

	if ev.TaskID != "" || ev.ErrorMsg != "" {
		errObj := map[string]any{}
		if ev.TaskID != "" {
			errObj["task_id"] = ev.TaskID
		}
		if ev.TaskName != "" {
			errObj["task_name"] = ev.TaskName
		}
		if ev.ErrorMsg != "" {
			errObj["message"] = ev.ErrorMsg
		}
		out["error"] = errObj
	}

	return out
}
