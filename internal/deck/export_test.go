package deck

import (
	"time"

	"github.com/0mega24/facet/internal/draw"
)

func init() {
	wakeTime = 2 * time.Second
	draw.RunRest = .3
}
