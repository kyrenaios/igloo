package backend

import (
	"math/rand/v2"
	"strconv"
	"time"
)

// NewOTID makes the client-side ID Instagram uses to recognise a repeated send.
func NewOTID() string {
	return strconv.FormatInt(time.Now().UnixMilli()<<22|rand.Int64N(1<<22), 10)
}
