package api

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/antresol-app/antresol-addon-weblink/internal/downloader"
)

// texts are what the addon says, by language and key.
var texts = map[string]map[string]string{
	"ru": {
		"search.label":        "Видео по ссылке",
		"card.download":       "Скачать",
		"card.inLibrary":      "Уже в медиатеке",
		"video.untitled":      "Видео %s",
		"quality.title":       "Качество",
		"quality.transcode":   "сервер может перекодировать при просмотре",
		"quality.empty":       "Подходящих форматов не нашлось",
		"state.queued":        "В очереди",
		"state.downloading":   "Скачано %d%%",
		"state.processing":    "Собираем файл",
		"state.importing":     "Добавляем в медиатеку",
		"state.done":          "Готово",
		"run.started":         "Загрузка началась",
		"run.queued":          "Добавлено в очередь",
		"run.already":         "Уже в очереди",
		"cancel.done":         "Загрузка отменена",
		"cancel.nothing":      "Нечего отменять",
		"removed":             "Убрано из списка",
		"error.unavailable":   "Видео недоступно или удалено",
		"error.sign_in":       "Для этого видео нужен вход или подтверждение возраста",
		"error.bot_check":     "Сайт просит проверку «не робот». Попробуйте позже",
		"error.live":          "Это прямой эфир: он идёт или ещё не начался. Скачать можно после окончания",
		"error.no_space":      "Мало места на диске",
		"error.no_permission": "Нет прав на запись в папку фильмов",
		"error.no_folder":     "Папка фильмов не задана или не найдена — проверьте настройки сервера",
		"error.stalled":       "Загрузка остановилась: 5 минут без прогресса",
		"error.other":         "Не удалось скачать видео. Подробности — в журнале расширения",
		"forbidden":           "Доступ запрещён",
		"forbidden.kid":       "Недоступно в детском профиле",
		"forbidden.limit":     "Недоступно для профиля с ограничением по возрасту",
		"forbidden.owner":     "Это может только тот, кто начал загрузку, или администратор",
		"busy":                "Видео уже добавляется в медиатеку",
		"slow":                "Поиск видео занимает слишком долго. Попробуйте ещё раз чуть позже",
		"bad":                 "Неверный запрос",
		"notfound":            "Не найдено",

		// the codes narrowed down by a reason
		"error.no_folder.empty":      "Папка фильмов пуста — подключён ли диск?",
		"error.no_folder.other_disk": "Диск с фильмами сменился или не подключён",
	},
	"en": {
		"search.label":        "Video from a link",
		"card.download":       "Download",
		"card.inLibrary":      "Already in the library",
		"video.untitled":      "Video %s",
		"quality.title":       "Quality",
		"quality.transcode":   "the server may transcode it while you watch",
		"quality.empty":       "No suitable formats",
		"state.queued":        "Queued",
		"state.downloading":   "Downloaded %d%%",
		"state.processing":    "Putting the file together",
		"state.importing":     "Adding to the library",
		"state.done":          "Done",
		"run.started":         "Download started",
		"run.queued":          "Added to the queue",
		"run.already":         "Already in the queue",
		"cancel.done":         "Download cancelled",
		"cancel.nothing":      "Nothing to cancel",
		"removed":             "Removed from the list",
		"error.unavailable":   "The video is unavailable or has been removed",
		"error.sign_in":       "This video needs a sign-in or an age check",
		"error.bot_check":     "The site asks to confirm you are not a bot. Try again later",
		"error.live":          "This live stream is on or has not started. Download it after it ends",
		"error.no_space":      "Not enough free space",
		"error.no_permission": "No permission to write to the movies folder",
		"error.no_folder":     "The movies folder is not set or not found — check the server settings",
		"error.stalled":       "The download stopped: no progress for 5 minutes",
		"error.other":         "Could not download the video. The addon's log has the details",
		"forbidden":           "Access denied",
		"forbidden.kid":       "Not available in a kid profile",
		"forbidden.limit":     "Not available for a profile with an age limit",
		"forbidden.owner":     "Only whoever started it or an administrator can do this",
		"busy":                "The video is already being added to the library",
		"slow":                "Looking up the video is taking too long. Try again in a moment",
		"bad":                 "Bad request",
		"notfound":            "Not found",

		// the codes narrowed down by a reason
		"error.no_folder.empty":      "The movies folder is empty — is the disk connected?",
		"error.no_folder.other_disk": "The movies disk has changed or is not connected",
	},
}

// text is the text of key in lang ("en", else Russian), formatted with args
// when there are any.
func text(lang, key string, args ...any) string {
	if lang != "en" {
		lang = "ru"
	}
	if len(args) > 0 {
		return fmt.Sprintf(texts[lang][key], args...)
	}
	return texts[lang][key]
}

// errorKey is the key of the text of a download tool's code; a code without one
// of its own is any other failure.
func errorKey(code downloader.Code) string {
	if key := "error." + string(code); texts["ru"][key] != "" {
		return key
	}
	return "error.other"
}

// errorText says why a download failed: what its reason has to say, where there
// is a text for it, else what its code has.
func errorText(lang string, code downloader.Code, reason downloader.Reason) string {
	if key := "error." + string(code) + "." + string(reason); texts["ru"][key] != "" {
		return text(lang, key)
	}
	return text(lang, errorKey(code))
}

// sizeText is an estimated size as people read it, «≈ 1,2 ГБ»; "" when unknown.
func sizeText(lang string, bytes int64) string {
	if bytes <= 0 {
		return ""
	}
	mega, giga := "МБ", "ГБ"
	if lang == "en" {
		mega, giga = "MB", "GB"
	}
	if n := math.Round(float64(bytes) / (1 << 20)); n < 1024 {
		return fmt.Sprintf("≈ %.0f %s", max(n, 1), mega)
	}
	n := strconv.FormatFloat(float64(bytes)/(1<<30), 'f', 1, 64)
	if lang != "en" {
		n = strings.Replace(n, ".", ",", 1)
	}
	return "≈ " + n + " " + giga
}
