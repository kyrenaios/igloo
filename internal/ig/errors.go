package ig

import (
	"context"
	"errors"
	"fmt"
	"net"
	"regexp"

	"go.mau.fi/mautrix-meta/pkg/instameow"
	"go.mau.fi/mautrix-meta/pkg/messagix/httpclient"
	"go.mau.fi/mautrix-meta/pkg/messagix/types"

	"igloo/internal/backend"
)

const homePage = "https://www.instagram.com/"

// accountProblem explains errors that mean the app must stop.
func accountProblem(err error) (reason, link string) {
	switch {
	case errors.Is(err, httpclient.ErrChallengeRequired), errors.Is(err, httpclient.ErrCheckpointRequired):
		return "Instagram wants you to confirm it's you. Open Instagram in your browser and follow the steps there.", homePage
	case errors.Is(err, httpclient.ErrAccountSuspended):
		return "Instagram says this account is suspended.", homePage
	case errors.Is(err, httpclient.ErrConsentRequired):
		return "Instagram wants you to accept new terms. Open Instagram in your browser to review them.", homePage
	case errors.Is(err, httpclient.ErrTokenInvalidated):
		return "Your Instagram session has ended. Import fresh cookies to log in again.", homePage
	case errors.Is(err, httpclient.ErrRateLimited):
		return "Instagram says you're sending too many requests. Wait a few hours before trying again.", ""
	case errors.Is(err, instameow.ErrInboxMissingViewer):
		return "Instagram didn't recognise the session. Check that you're still logged in in your browser.", homePage
	}
	return "", ""
}

var urlRegex = regexp.MustCompile(`https?://[^\s"]+`)

// friendly shortens library errors. URLs are dropped because they can contain tokens.
func friendly(err error) error {
	var refused refusedError
	var gql *types.GraphQLError
	var netErr net.Error
	switch {
	case err == nil:
		return nil
	case errors.As(err, &refused):
		return refused.err
	case errors.Is(err, backend.ErrStopped):
		return backend.ErrStopped
	case errors.Is(err, context.DeadlineExceeded):
		return errors.New("Instagram took too long to answer")
	case errors.Is(err, instameow.ErrMediaNotFound):
		return errors.New("this post isn't available any more")
	case errors.As(err, &gql) && gql.Message != "":
		return fmt.Errorf("Instagram refused: %s", urlRegex.ReplaceAllString(gql.Message, "[link]"))
	case errors.As(err, &netErr):
		return errors.New("can't reach Instagram; check your internet connection")
	}
	return errors.New(urlRegex.ReplaceAllString(err.Error(), "[link]"))
}
