package cli

import (
	"fmt"
	"net/http"
	"net/url"

	"github.com/nickreck/guild/internal/client"
	"github.com/nickreck/guild/internal/daemon"
	"github.com/nickreck/guild/internal/store"
)

const linkUsage = "link ls ITEM [--json] | add ITEM builds-on|related-to OTHER | keep LINK | rm LINK"

// linkKinds maps the words of `link add` to the kinds the daemon takes.
var linkKinds = map[string]string{"builds-on": store.LinkBuildsOn, "related-to": store.LinkRelatedTo}

// linkCmd links commissions and errands to each other: ITEM and OTHER are their ids.
func linkCmd(args []string) error {
	if len(args) < 2 {
		return usageErr(linkUsage)
	}
	verb, rest := args[0], args[1:]
	switch {
	case verb == "ls" && len(rest) >= 1 && (len(rest) == 1 || len(rest) == 2 && rest[1] == "--json"):
		return linkList(rest[0], len(rest) == 2)
	case verb == "add" && len(rest) == 3 && linkKinds[rest[1]] != "":
		return linkPrint(http.MethodPost, "/v1/links", daemon.LinkCreateRequest{From: rest[0], To: rest[2], Kind: linkKinds[rest[1]]})
	case verb == "keep" && len(rest) == 1:
		return linkPrint(http.MethodPost, "/v1/links/"+url.PathEscape(rest[0])+"/confirm", nil)
	case verb == "rm" && len(rest) == 1:
		return client.Do(http.MethodDelete, "/v1/links/"+url.PathEscape(rest[0]), nil, nil)
	}
	return usageErr(linkUsage)
}

func linkList(item string, asJSON bool) error {
	var list daemon.LinkList
	if err := client.Do(http.MethodGet, "/v1/links?item="+url.QueryEscape(item), nil, &list); err != nil {
		return err
	}
	if asJSON {
		return dumpJSON(list)
	}
	if len(list.Links) == 0 {
		fmt.Println("No linked work.")
	}
	for _, l := range list.Links {
		fmt.Println(linkLine(l, item))
	}
	return nil
}

// linkPrint sends a request that answers with one link and prints it from its from end.
func linkPrint(method, path string, body any) error {
	var v daemon.LinkView
	if err := client.Do(method, path, body, &v); err != nil {
		return err
	}
	fmt.Println(linkLine(v, v.FromID))
	return nil
}

// linkLine is one link as seen from item: its state, how item stands to the other end, that item and
// the link's id.
func linkLine(l daemon.LinkView, item string) string {
	other, how := l.To, "builds on"
	switch {
	case l.Kind == store.LinkRelatedTo:
		how = "related to"
		if l.ToID == item {
			other = l.From
		}
	case l.ToID == item:
		other, how = l.From, "built on by"
	}
	return fmt.Sprintf("%-9s %-11s %-10s %s (%s)  %s", l.State, how, other.Kind, other.Title, other.ID, l.ID)
}
