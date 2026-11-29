package api

import (
	"maps"
	"regexp"
	"slices"
	"testing"

	"github.com/antresol-app/antresol-addon-weblink/internal/downloader"
	"github.com/antresol-app/antresol-addon-weblink/internal/queue"
)

func TestStringsComplete(t *testing.T) {
	ru, en := texts["ru"], texts["en"]
	if len(texts) != 2 || len(ru) == 0 {
		t.Fatalf("languages: %v", slices.Collect(maps.Keys(texts)))
	}
	if got, want := slices.Sorted(maps.Keys(en)), slices.Sorted(maps.Keys(ru)); !slices.Equal(got, want) {
		t.Errorf("en has %q\nru has %q", got, want)
	}
	verbs := regexp.MustCompile(`%.`)
	for key := range ru {
		if ru[key] == "" || en[key] == "" {
			t.Errorf("%s is empty", key)
		}
		if got, want := verbs.FindAllString(en[key], -1), verbs.FindAllString(ru[key], -1); !slices.Equal(got, want) {
			t.Errorf("%s: en formats %q, ru %q", key, got, want)
		}
	}
	codes := []downloader.Code{
		downloader.CodeUnavailable, downloader.CodeSignIn, downloader.CodeBotCheck, downloader.CodeLive, downloader.CodeNoSpace,
		downloader.CodeNoPermission, downloader.CodeNoFolder, downloader.CodeStalled, downloader.CodeFormat, downloader.CodeOther,
	}
	for _, code := range codes {
		key := "error." + string(code)
		// a format that is gone reads as any other failure
		if code == downloader.CodeFormat {
			key = "error.other"
		}
		for _, lang := range []string{"ru", "en"} {
			want, ok := texts[lang][key]
			if !ok {
				t.Errorf("%s: no %s", lang, key)
			}
			if got := errorText(lang, code, ""); got != want {
				t.Errorf("%s: %s reads %q, want %q", lang, code, got, want)
			}
		}
	}
	if got := errorText("en", "from a newer version", ""); got != en["error.other"] {
		t.Errorf("an unknown code reads %q", got)
	}
}

func TestText(t *testing.T) {
	for _, c := range []struct{ got, want string }{
		{text("ru", "state.downloading", 42), "Скачано 42%"},
		{text("en", "state.downloading", 0), "Downloaded 0%"},
		{text("ru", "search.label"), "Видео по ссылке"},
		{text("ru", "video.untitled", "x"), "Видео x"},
		{text("en", "video.untitled", "x"), "Video x"},
		{text("en", "card.download"), "Download"},
		{text("ru", "error.stalled"), "Загрузка остановилась: 5 минут без прогресса"},
		{text("en", "error.bot_check"), "The site asks to confirm you are not a bot. Try again later"},
		{text("ru", "forbidden.owner"), "Это может только тот, кто начал загрузку, или администратор"},
		{text("ru", "slow"), "Поиск видео занимает слишком долго. Попробуйте ещё раз чуть позже"},
		{text("en", "slow"), "Looking up the video is taking too long. Try again in a moment"},
	} {
		if c.got != c.want {
			t.Errorf("%q, want %q", c.got, c.want)
		}
	}
}

// A job says which trouble with the movies folder stopped it.
func TestFolderReasons(t *testing.T) {
	for reason, want := range map[downloader.Reason][2]string{
		"": {"Папка фильмов не задана или не найдена — проверьте настройки сервера",
			"The movies folder is not set or not found — check the server settings"},
		downloader.ReasonEmptyFolder: {"Папка фильмов пуста — подключён ли диск?",
			"The movies folder is empty — is the disk connected?"},
		downloader.ReasonOtherDisk: {"Диск с фильмами сменился или не подключён",
			"The movies disk has changed or is not connected"},
		"from a newer version": {"Папка фильмов не задана или не найдена — проверьте настройки сервера",
			"The movies folder is not set or not found — check the server settings"},
	} {
		failed := job(id1, anna, queue.StateError)
		failed.ErrorCode, failed.ErrorReason = downloader.CodeNoFolder, reason
		e := newEnv(t, failed)
		for lang, text := range map[string]string{"ru": want[0], "en": want[1]} {
			who := anna
			who.Lang = lang
			wantBody(t, e.get(who, "/api/app/state?ref=v:"+id1), 200,
				`{"ways":{"save":{"active":false,"text":"`+text+`"}}}`)
		}
	}
}

func TestSizeText(t *testing.T) {
	for _, c := range []struct {
		bytes  int64
		ru, en string
	}{
		{0, "", ""},
		{-5, "", ""},
		{1, "≈ 1 МБ", "≈ 1 MB"},
		{240 << 20, "≈ 240 МБ", "≈ 240 MB"},
		{240<<20 + 600<<10, "≈ 241 МБ", "≈ 241 MB"},
		{1<<30 - 600<<10, "≈ 1023 МБ", "≈ 1023 MB"},
		// never «1024 МБ»
		{1<<30 - 1, "≈ 1,0 ГБ", "≈ 1.0 GB"},
		{1288490189, "≈ 1,2 ГБ", "≈ 1.2 GB"},
		{150 << 30, "≈ 150,0 ГБ", "≈ 150.0 GB"},
	} {
		if ru, en := sizeText("ru", c.bytes), sizeText("en", c.bytes); ru != c.ru || en != c.en {
			t.Errorf("%d: %q %q, want %q %q", c.bytes, ru, en, c.ru, c.en)
		}
	}
}
