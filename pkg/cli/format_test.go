package cli

import "testing"

func TestFormatNumber(t *testing.T) {
	tests := []struct {
		input    int
		expected string
	}{
		{0, "0"},
		{1, "1"},
		{12, "12"},
		{123, "123"},
		{1234, "1,234"},
		{12345, "12,345"},
		{123456, "123,456"},
		{1234567, "1,234,567"},
		{12345678, "12,345,678"},
		{123456789, "123,456,789"},
		{1000, "1,000"},
		{1000000, "1,000,000"},
		{3047982, "3,047,982"},
		{2816814, "2,816,814"},
		{24025, "24,025"},
	}

	for _, tt := range tests {
		result := formatNumber(tt.input)
		if result != tt.expected {
			t.Errorf("formatNumber(%d) = %q, expected %q", tt.input, result, tt.expected)
		}
	}
}
