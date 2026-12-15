package content

import "unicode"

const wordsPerMinute = 200

// ReadingTime converts a word count to minutes, rounded up.
func ReadingTime(words int) int {
	minutes := words / wordsPerMinute
	if words%wordsPerMinute > 0 {
		minutes++
	}
	return minutes
}

// CountWords counts runs of letters and digits, which works for scripts that
// separate words with spaces, including Arabic.
func CountWords(text string) int {
	words := 0
	inWord := false
	for _, r := range text {
		isWord := unicode.IsLetter(r) || unicode.IsNumber(r)
		if isWord && !inWord {
			words++
		}
		inWord = isWord
	}
	return words
}
