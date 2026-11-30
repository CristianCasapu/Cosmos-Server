package telegram

import "github.com/azukaar/cosmos-server/src/utils"

// moreHighKinds are the kinds of high severity that TestHighSeverityEventsAreCritical
// covers besides its own list.
var moreHighKinds = []string{utils.SecUPnPPortOpened, utils.SecExposeOpened, utils.SecEdgeBlocked, utils.SecVPNChanged, utils.SecVPNLocked}
