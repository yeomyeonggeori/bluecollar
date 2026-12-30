package loop

import (
	"encoding/base64"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"strings"
)

const pixelsPerImageToken = 750

func imageTokens(dataBase64 string) int {
	budget := min(len(dataBase64)/charactersPerToken, maximumTokensPerImage)
	header, _, errorValue := image.DecodeConfig(base64.NewDecoder(base64.StdEncoding, strings.NewReader(dataBase64)))
	if errorValue != nil {
		return budget
	}
	return min(header.Width*header.Height/pixelsPerImageToken, budget)
}
