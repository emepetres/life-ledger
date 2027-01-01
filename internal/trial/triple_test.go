package trial

import "testing"

func TestTriple(t *testing.T) {
	tests := []struct {
		name string
		n    int
		want int
	}{
		{"zero", 0, 0},
		{"positive", 4, 12},
		{"negative", -5, -15},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Triple(tt.n); got != tt.want {
				t.Errorf("Triple(%d) = %d, want %d", tt.n, got, tt.want)
			}
		})
	}
}
