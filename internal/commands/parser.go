// Package commands owns the documented command surface and shared authorization.
package commands

import (
	"errors"
	"strconv"
	"strings"
	"time"
)

type Command struct {
	Name    string
	Args    []string
	RawArgs string
}

var heads = func() map[string]bool {
	m := map[string]bool{}
	for _, s := range strings.Fields("/start /gfilter gpid lock unlock settings limit limitcount limittime strict strictmode strictmute addadmin remadmin adminlist setmaxchar setminchar setautolock remautolock autolockstatus flood floodmode floodcount warn remwarn remwarns setwarn setwarnban setwarnmute warnlist ban unban banlist silent unsilent silentlist kick unkick mute unmute ban+ upanel setowner remowner ownerlist promote demote modlist settempmod setvip remvip viplist settempvip exempt remexempt exemptlist del setautoclean remautoclean clean addfilter filterwarn filterban filtermute remfilter filterlist defaultfilter filter welcome setwelcome getwelcome resetwelcome setwelcometime setwelcomemedia forceadd setforceadd forceaddtime setforceaddtext delforceaddtext forceaddstatus cleanforceadd stats addstats rankstats totalstats weeklystats userstats setautostats remautostats statsstatus forcejoin setforcejointext delforcejointext forcejoinstatus setanswer answerlist font news echo time date bio addsticker delsticker createpack delpack packlist tophoto tosticker togif poem joke azan currency id tr info joindate nickname setnickname delnickname nicknamelist tag asl myasl setasl delasl setglobalasl rules setrules delrules getmeans getpro link setlink dellink createlink pin unpin weather setphoto") {
		m[s] = true
	}
	return m
}()

var durationMultipliers = map[string]time.Duration{
	"m":       time.Minute,
	"minutes": time.Minute,
	"h":       time.Hour,
	"hours":   time.Hour,
	"d":       24 * time.Hour,
	"days":    24 * time.Hour,
	"w":       7 * 24 * time.Hour,
	"weeks":   7 * 24 * time.Hour,
}

func Parse(text string) (Command, bool) {
	f := strings.Fields(text)
	if len(f) == 0 {
		return Command{}, false
	}
	head := strings.ToLower(f[0])
	skip := 1
	if len(f) > 1 {
		pair := head + " " + strings.ToLower(f[1])
		if pair == "panel pv" || pair == "fortune telling" || pair == "autoclean stats" {
			head = pair
			skip = 2
		}
	}
	if !heads[head] && head != "panel pv" && head != "fortune telling" && head != "autoclean stats" {
		return Command{}, false
	}
	raw := strings.TrimSpace(text)
	for i := 0; i < skip; i++ {
		pos := strings.IndexAny(raw, " \t\r\n")
		if pos < 0 {
			raw = ""
			break
		}
		raw = strings.TrimSpace(raw[pos:])
	}
	return Command{Name: head, Args: f[skip:], RawArgs: raw}, true
}
func Duration(args []string) (time.Duration, error) {
	if len(args) == 0 || len(args) > 2 {
		return 0, errors.New("duration requires a positive amount and optional unit")
	}
	amount := args[0]
	unit := "m"
	if len(args) == 2 {
		unit = strings.ToLower(args[1])
	} else {
		for i, r := range amount {
			if r < '0' || r > '9' {
				unit = strings.ToLower(amount[i:])
				amount = amount[:i]
				break
			}
		}
	}
	n, e := strconv.ParseInt(amount, 10, 32)
	if e != nil || n < 1 {
		return 0, errors.New("duration amount invalid")
	}
	mul, ok := durationMultipliers[unit]
	if !ok || n > int64(366*24*time.Hour/mul) {
		return 0, errors.New("duration unit or bound invalid")
	}
	return time.Duration(n) * mul, nil
}
