package docsbottest

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// The fake's similarity gives pg_trgm's values, so the fake ranks fuzzy
// matches like Postgres does.
func TestSimilarity_matchesPgTrgm(t *testing.T) {
	tests := []struct {
		a, b string
		want float64
	}{
		{"word", "WORD", 1},
		{"Паспорт", "паспрот", 4.0 / 12},
		{"Пасспорт", "паспорт", 7.0 / 10},
		{"1000 рублей", "100%", 4.0 / 12},
		{"Паспорт РК", "паспрот", 4.0 / 15},
		{"", "паспорт", 0},
		{"%", "%", 0},
	}
	for _, tt := range tests {
		t.Run(tt.a+"/"+tt.b, func(t *testing.T) {
			require.InDelta(t, tt.want, similarity(tt.a, tt.b), 1e-9)
		})
	}
}

// The same for strict_word_similarity(): only the closest words of the text count.
func TestStrictWordSimilarity_matchesPgTrgm(t *testing.T) {
	tests := []struct {
		query, text string
		want        float64
	}{
		{"word", "two words", 4.0 / 7},
		{"паспрот", "Паспорт Иванов Иван", 4.0 / 12},
		{"выписка", "Расписка о займе", 4.0 / 13},
		{"справка", "Справочник телефонов школы", 5.0 / 14},
		{"договр", "Дополнительное соглашение к договору займа", 5.0 / 11},
		{"выпска", "Выписка из банка.csv", 5.0 / 10},
		{"договр аренды", "Новый договор аренды квартиры", 12.0 / 17},
		{"договор аренды", "Договор купли-продажи и аренды", 8.0 / 15},
		{"код", "Кот", 2.0 / 6},
		{"договр", "Трудовая книжка, скан", 0},
		{"%", "%", 0},
		{"слово", "", 0},
	}
	for _, tt := range tests {
		t.Run(tt.query+"/"+tt.text, func(t *testing.T) {
			require.InDelta(t, tt.want, strictWordSimilarity(tt.query, tt.text), 1e-9)
		})
	}
}
