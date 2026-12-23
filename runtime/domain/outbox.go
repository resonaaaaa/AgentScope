package domain

type OutboxEvent struct {
	TaskEvent
	OutboxID   string `json:"-"`
	ClaimToken string `json:"-"`
	Attempts   int    `json:"-"`
}
