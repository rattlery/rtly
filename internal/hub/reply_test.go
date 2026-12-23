package hub_test

import (
	"net/http"
	"testing"

	"github.com/rattlery/rtly/internal/hub"
)

func TestRepliesShowTheHubsOwnMessage(t *testing.T) {
	t.Parallel()

	body := []byte(`{"error":"LIMIT","message":"alice has published 5 times this hour."}`)

	for _, test := range []struct{ got, want string }{
		{
			hub.BusyReply("1260", body),
			"alice has published 5 times this hour. Try again in 21 minutes.",
		},
		{hub.BusyReply("7200", body), "alice has published 5 times this hour. Try again in 2 hours."},
		{hub.BusyReply("5", []byte(`{"error":"BUSY"}`)), hub.BusyMessage("5")},
		{
			hub.BusyReply("", []byte(`{"error":"QUOTA","message":"limit reached, try again tomorrow"}`)),
			"limit reached, try again tomorrow.",
		},
		{
			hub.ServerReply(http.StatusInsufficientStorage, []byte(`{"error":"FULL","message":"the disk is full"}`),
				". Nothing was published"),
			"the disk is full. Nothing was published. Try again later, or write to info@rattlery.com if it lasts.",
		},
		{hub.ServerReply(http.StatusBadGateway, nil, ""), hub.ServerProblem(http.StatusBadGateway)},
	} {
		if test.got != test.want {
			t.Errorf("got %q, want %q", test.got, test.want)
		}
	}
}
