package sub

import (
	_ "embed"
	"encoding/json"
	"fmt"

	"golang.org/x/text/language"
)

type importText struct {
	Lang, Dir, Title, Add, Hint, Open, Copy                    string
	ShowQR, HideQR, QRAlt                                      string
	Download, Downloads, Region, US, Or, KZ, More              string
	Routing, RouteHint, InstallRules, CopyRules, DownloadRules string
	Privacy, Copied, Prompt                                    string
}

//go:embed import_language.json
var importLanguageData []byte

var importTranslations, importMatcher = loadImportLanguages()

func loadImportLanguages() ([]importText, language.Matcher) {
	var translations []importText
	if err := json.Unmarshal(importLanguageData, &translations); err != nil {
		panic(err)
	}
	tags := make([]language.Tag, len(translations))
	for i, t := range translations {
		tags[i] = language.MustParse(t.Lang)
	}
	return translations, language.NewMatcher(tags)
}

func importLanguage(header, app string) importText {
	_, index := language.MatchStrings(importMatcher, header)
	text := importTranslations[index]
	text.Add = fmt.Sprintf(text.Add, app)
	text.Open = fmt.Sprintf(text.Open, app)
	text.Download = fmt.Sprintf(text.Download, app)
	return text
}
