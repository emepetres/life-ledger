package trial

import "testing"

func TestSextuple(t *testing.T) {
	tests := []struct {
		name string
		n    int
		want int
	}{
		{"zero", 0, 0},
		{"positive", 2, 12},
		{"negative", -3, -18},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Sextuple(tt.n); got != tt.want {
				t.Errorf("Sextuple(%d) = %d, want %d", tt.n, got, tt.want)
			}
		})
	}
}
