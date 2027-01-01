package trial

import "testing"

func TestDouble(t *testing.T) {
	tests := []struct {
		name string
		n    int
		want int
	}{
		{"zero", 0, 0},
		{"positive", 3, 6},
		{"negative", -4, -8},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Double(tt.n); got != tt.want {
				t.Errorf("Double(%d) = %d, want %d", tt.n, got, tt.want)
			}
		})
	}
}
