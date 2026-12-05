package attachment

import (
	"context"
	"encoding/base64"
	"fmt"
	"time"
)

const DefaultMaxConversationBytes int64 = 500 << 20
const DefaultMaxTotalBytes int64 = 2 << 30
const DefaultExtractionTimeout = 20 * time.Second

type Limits struct {
	MaxConversationBytes int64
	MaxTotalBytes        int64
	ExtractionTimeout    time.Duration
}

func DefaultLimits() Limits {
	return Limits{DefaultMaxConversationBytes, DefaultMaxTotalBytes, DefaultExtractionTimeout}
}

func (l Limits) Validate() error {
	if l.MaxConversationBytes < 1 || l.MaxConversationBytes > 1<<40 || l.MaxTotalBytes < 1 || l.MaxTotalBytes > 1<<40 {
		return fmt.Errorf("attachment storage quotas must be positive and at most 1 TiB")
	}
	if l.ExtractionTimeout < time.Millisecond || l.ExtractionTimeout > DefaultExtractionTimeout {
		return fmt.Errorf("attachment extraction timeout must be between 1ms and 20s")
	}
	return nil
}

// ConfigureLimits is optional and startup-only. New always enables defaults.
func (s *Service) ConfigureLimits(ctx context.Context, limits Limits) error {
	if err := limits.Validate(); err != nil {
		return err
	}
	if err := s.acquire(ctx); err != nil {
		return err
	}
	defer s.release()
	if s.limitsConfigured || s.uploadStarted || s.stop != nil {
		return fmt.Errorf("attachment limits are startup-only")
	}
	s.limits = limits
	s.limitsConfigured = true
	return nil
}

// Reserve bounded JSON expansion, page metadata and per-record overhead up front.
// Charge ready/error records too, so tiny/empty files cannot grow an unbounded
// metadata collection. Existing larger extracted records are charged in full.
func (s *Service) allowances() (text, image int64) {
	textBytes, pages := s.extractOptions.MaxTextBytes, s.extractOptions.MaxPages
	if textBytes == 0 {
		textBytes = DefaultMaxTextBytes
	}
	if pages == 0 {
		pages = DefaultMaxPages
	}
	text = int64(textBytes)*6 + int64(pages+2)*128 + 4096
	image = int64(base64.StdEncoding.EncodedLen(MaxNormalizedImageBytes)+base64.StdEncoding.EncodedLen(MaxThumbnailBytes)) + 4096
	return
}

func (s *Service) uploadBudget(ctx context.Context, id, mime string) (int64, *Error, error) {
	text, image := s.allowances()
	usage, err := s.repo.AttachmentUsage(ctx, id, text, image)
	if err != nil {
		return 0, nil, err
	}
	reserve := text
	if IsImage(mime) {
		reserve = image
	}
	remaining := func(limit, used int64) int64 {
		if used < 0 || used > limit || reserve > limit-used {
			return -1
		}
		return limit - used - reserve
	}
	conversation := remaining(s.limits.MaxConversationBytes, usage.ConversationBytes)
	total := remaining(s.limits.MaxTotalBytes, usage.TotalBytes)
	if conversation <= total {
		return conversation, &Error{"attachment_conversation_quota_exceeded", "conversation attachment quota reached (including prepared-content allowance); remove attachments or delete this chat"}, nil
	}
	return total, &Error{"attachment_total_quota_exceeded", "total attachment quota reached (including prepared-content allowance); remove attachments or delete chats"}, nil
}
