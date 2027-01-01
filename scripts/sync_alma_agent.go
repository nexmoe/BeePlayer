//go:build ignore

// sync_alma_agent imports selected Agent policies from a local Alma commit.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const pinnedAlma = "53ed35a2f89d077d7928c1067fdf82ae185f9432"
const retryOutput = "internal/harness/alma_retry_gen.go"

type sourceFile struct {
	path  string
	names string
}

var retrySources = []sourceFile{
	{"server-go/internal/turns/retry.go", "maxEmptyStreamRetries retryMax retryTotalMax retryBaseDelayMs retryMaxDelayMs retryAfterCapMs emptyRetryDelay budgetFail backoffMs retryDelayMs"},
	{"server-go/internal/turns/retryshell.go", "http499RE isRetryableTurnErrorAt isRetryableTurnErrorMatch streamTerminationMessages streamTerminationCodes isStreamTermination usageLimitRE unreachRE nanRE errChain fatalProviderError jsDateParse retryAfterHeader retryAfterMsOf"},
	{"server-go/internal/turns/runlimits.go", "turnLimitErrorName"},
	{"server-go/internal/turns/publicerror.go", "finiteNum"},
	{"server-go/internal/jsonx/jsonx.go", "jsWhitespace TrimJS StringToNumber toLower"},
}

// Keep the policy and protocol regressions pinned to the same upstream
// revision. Session ownership, storage and event delivery stay in BeePlayer.
const (
	turns    = "server-go/internal/turns/"
	sessions = "server-go/internal/acpsession/"
)

type module struct {
	output, pkg, imports string
	files                []sourceFile
}

const (
	almabase = "server-go/internal/"
	byokPath = "internal/harness/byok/"
)

const nativeApp = "desktop-native/internal/app/"

var executionModules = []module{
	{"internal/harness/acpcli/alma_agy_tools_gen.go", "acpcli", `"fmt";"regexp";"strings"
 "github.com/nexmoe/BeePlayer/internal/ai/jsjson"`, []sourceFile{
		{almabase + "herdrtranscript/helpers.go", "getU"},
		{almabase + "herdrtranscript/parse_agy.go", "agyAsk agyArg coalesce AgyTool reAgyMCP"},
	}},
	{"internal/harness/acpcli/alma_agy_gen.go", "acpcli", `"bytes";"encoding/json";"fmt";"os";"path/filepath";"regexp";"strings";"sync";"time"
 "github.com/nexmoe/BeePlayer/internal/ai/jsjson"`, []sourceFile{
		{sessions + "agysubagents.go", "agyPollEvery agyUUIDPrefix agyTask agySubagents newAgySubagents agyString agyLaunches agySubagents.ours agySubagents.send agySubagents.fold agySubagents.taskOf agySubagents.close jsValue agySubagents.EndTurn agySubagents.poll agySubagents.scan agySubagents.locate agyOpensWith agyStopped oneLine"},
		{sessions + "updates.go", "nilIfEmpty"},
	}},
	{"internal/harness/acpcli/alma_agy_gen_test.go", "acpcli", `"os";"path/filepath";"strings";"testing";"time"`, []sourceFile{
		{sessions + "agysubagents_test.go", "agyMain agySubA agySubB agyRig.say agyRig.launch agyRig.write agyRig.opened agyRig.scan agyRig.want agyReads agyRead agyTells agySent agyEnds TestAgySubagentsAreTasks TestAgySubagentsLaterTurn TestAgySubagentsStopAndFailure TestAgySubagentsForwarded"},
	}},
	{"internal/ui/sidebar/agentpane/alma_joined_gen.go", "agentpane", `"bytes";"crypto/sha256";"encoding/hex";"errors";"image";"image/color";"image/draw";"image/jpeg";"image/png";"os";"path/filepath";"strings"`, []sourceFile{
		{almabase + "gallery/joined.go", "joinMost joinLong joinOver joinShort joinSamples joinBand errNotParts joinedFile joinParts joinLines joinOverlap"},
	}},
	{"internal/ui/sidebar/agentpane/alma_sources_gen.go", "agentpane", `"encoding/json";"strings";"strconv";"net/url"
 "github.com/nexmoe/BeePlayer/internal/ui/sidebar/agentpane/internal/searchlist"`, []sourceFile{
		{nativeApp + "src_state.go", "srcResult"},
		{nativeApp + "src_sources.go", "srcParseOutput srcHostname"},
		{nativeApp + "src_mcpsearch.go", "srcMCPPages srcSearchRows srcLinked srcResult.linked"},
		{nativeApp + "src_cite.go", "srcCiteScheme srcRewriteCites srcCiteAt srcCiteRef"},
		{nativeApp + "md_fence.go", "mdFenceOpen mdFenceCloses"},
	}},
	{"internal/harness/alma_status_gen.go", "harness", `"bytes";"encoding/json";"regexp";"strconv";"strings"
 "github.com/nexmoe/BeePlayer/internal/ai"`, []sourceFile{
		{nativeApp + "tk_task.go", "tkNonTerminal tkTerminalTaskStatus tkHasAsyncLaunchText tkIsAsyncLaunchOutput"},
		{turns + "retrystatus.go", "retryLayerRequest retryLayerTurn maxRetryMsgRunes retryRedactBearerRE retryRedactKeyRE retryWrapPrefixRE retryErrPrefixRE retryHTMLTitleRE retryHTMLTagRE retryStatusCodeRE retryOuterWrapRE retrySpacesRE sanitizeRetryMessage statusCodeFromText isRetryClearingChunk"},
	}},
	{"internal/harness/alma_status_gen_test.go", "harness", `"encoding/json";"testing"`, []sourceFile{
		{nativeApp + "tk_subagent_status_test.go", "TestTkNonTerminalAndAsyncLaunchOutput"},
	}},
	{"internal/ui/sidebar/agentpane/alma_retry_key_gen.go", "agentpane", `"time"`, []sourceFile{
		{nativeApp + "retry_key.go", "retryTurnGap retryTurnState"},
	}},
	{"internal/harness/acpcli/alma_updates_gen.go", "acpcli", `"math";"regexp";"sort";"strconv";"strings"
 "github.com/nexmoe/BeePlayer/internal/ai/jsjson"`, []sourceFile{
		{sessions + "compaction.go", "CompactionKind CompactionStarted CompactionCompleted CompactionFailed CompactionStatus compactionFailedRE compactionReasonCode CompactionStatusOf FormatCompactionFailure IsCompactionStatusOnly"},
		{sessions + "progresstick.go", "IsProgressTick"},
		{sessions + "toolerror.go", "strOf blocksText objectText exitCodeOf exitCodeMentionRE jsNumber ToolErrorText WithReadableToolError"},
		{sessions + "askquestion.go", "QuestionOption QuestionItem QuestionAnswer ParsedQuestion jrec asRec jrec.get jrec.has jrec.keys jrec.str optionMetaKey enumOptionSource isFreeText agyFreeQuestion isMultiSelect parseElicitationOptions hasLabel ParseElicitation firstNonEmpty rawQ uniqueNonEmpty answerKeyFor permissionShape parseClaudePermission boolField parseCodexPermission ParsePermissionMeta normalizedAnswer ElicitationResponseContent PermissionOutcomeMeta"},
	}},
	{"internal/harness/acpcli/alma_updates_gen_test.go", "acpcli", `"encoding/json";"reflect";"testing"
 "github.com/nexmoe/BeePlayer/internal/ai/jsjson"`, []sourceFile{
		{sessions + "helpers_test.go", "jsonMap chunk failed TestCompactionStatus TestToolErrorText TestWithReadableToolError"},
		{sessions + "progresstick_test.go", "TestIsProgressTick"},
		{sessions + "askquestion_test.go", "decode TestParseElicitationTwoQuestions TestParseElicitationSingleAndRejects TestParseElicitationAgyAcp TestParsePermissionMetaClaude TestParsePermissionMetaCodex"},
	}},
	{"internal/ui/sidebar/agentpane/alma_presentation_gen.go", "agentpane", `"strings"
 "github.com/nexmoe/BeePlayer/internal/harness"`, []sourceFile{
		{nativeApp + "ux25_toolexpand.go", "ux25ToolDefaultOpen"},
		{nativeApp + "messages_tool_task.go", "msgAcpNames msgSubParts"},
		{nativeApp + "w5_reasoning.go", "w5IsImagePart"},
	}},
	{"internal/harness/alma_answer_gen.go", "harness", `"strings";"encoding/json"`, []sourceFile{
		{nativeApp + "n1_messages.go", "n1PromoteIndex n1NonAnswerTurnEnds n1ClaudeThinking"},
	}},
	{"internal/harness/alma_answer_gen_test.go", "harness", `"testing";"encoding/json"`, []sourceFile{
		{nativeApp + "n1_promote_test.go", "n1PromoteMsg TestN1PromoteSkipsClaudeThinkingAndCutOffTurns"},
	}},
	{byokPath + "alma_gateway_gen.go", "byok", `"bytes";"io";"math";"net/http";"net/url";"os";"path/filepath";"strings";"regexp";"time";"errors";"slices";"strconv";"unicode/utf16"
 "github.com/nexmoe/BeePlayer/internal/ai/jsjson"
 "github.com/nexmoe/BeePlayer/internal/harness/byok/internal/hermes"
 "github.com/nexmoe/BeePlayer/internal/ai/providerutils"
 "github.com/nexmoe/BeePlayer/internal/harness/byok/internal/jsonx"
 "github.com/nexmoe/BeePlayer/internal/harness/byok/internal/lazyre"`, []sourceFile{
		{turns + "provideropts.go", "forcedResponsesRE forcedResponsesReasoningOptions ForcedResponsesReasoningOptions"},
		{turns + "repair.go", "normalizeKey toolNameAliases errAliasLookup aliasesFor repairFenceRE stripMarkdownFence hasProtoKeyDeep normalizeObjectBraces isRepairHex escapeControlCharsInStrings tryParseRelaxedObject toolNamespaceRe stripToolNamespace resolveToolName"},
		{turns + "mcp.go", "asciiLower"},
		{turns + "rawcustom.go", "withCustomUserAgent modelHeaders withModelExtraBody spreadOf spreadEntries bodyValue withBody rawStreamOptionsRe rawStreamUsageFallback rawBodyRewrite"},
		{almabase + "providers/hints.go", "positive knownLevels levelsOf nullish tiersOf IsMagpieProvider isMagpieItem gatewayModelName saysTakesTools takesImages magpieToolAndVisionHints applyGatewayModelHints drawsImages openAIOwnModel GatewayModelAPIFormat CustomAPIFormat"},
		{almabase + "providers/test.go", "defaultTestModel"},
		{almabase + "providers/icon.go", "AtMagpieGateway"},
		{almabase + "providers/embedders.go", "embeds"},
		{almabase + "providers/g338_keyroutes.go", "keyRoute keyRouteStrings parseKeyRoutes keyRouteGlob keyRouteFor"},
		{almabase + "turnprep/limits.go", "ApplyAcceptance ApplyRejection"},
		{almabase + "turnprep/compact.go", "ObservedLimits limitEntry EffectiveContextWindow"},
		{almabase + "turnprep/stream.go", "streamInactivityTimeoutMs toolExecutionTimeoutMs maxLLMTimerMs toolTimeoutDefaultMs toolTimeoutLongMs toolTimeoutMaxMs StreamInputs imageGenModel BuildStream ServiceTierHeader"},
		{almabase + "turnprep/request.go", "stringsAny"},
		{turns + "runner.go", "brokenLeakNudge maxBrokenLeakContinues maxSteps rowWriteInterval rowWriteIntervalMax rowBytesPerSecond activePathRefresh stepsTimeout fenceTimeout traceTimeout broadcastTimeout bridgeCallTimeout defaultAutoContinue anthropicBetaHeader"},
	}},
	{byokPath + "alma_gateway_gen_test.go", "byok", `"io";"net/http";"os";"path/filepath";"reflect";"strings";"sync";"testing";"slices";"bytes";"math";"time";"fmt"
 "github.com/nexmoe/BeePlayer/internal/ai/provider"
 "github.com/nexmoe/BeePlayer/internal/harness/byok/internal/jsonx"`, []sourceFile{
		{turns + "localfinish_test.go", "strPtr"},
		{turns + "helpers_test.go", "TestFixSSELine TestIsKeepaliveSSELine TestSSEFixReader debugSink debugSink.SSEDebugActive debugSink.SSEDebug TestSSEFixDebugLines"},
		{almabase + "turnprep/limits_test.go", "TestApplyRejectionGuards"},
		{almabase + "providers/g399_multikey_test.go", "fakeKeyFetch fakeKeyFetch.do freshKeyHits keyReq answer TestG399RotatesAndRemembers TestG399ForgetsAFailedHit TestG399KeyProblemBodies TestG399Slots TestG399FingerprintMatchesNode TestG399HitsTTLAndCap"},
		{turns + "b5_test.go", "TestWithMaxCompletionTokens TestParseCustomHeaders"},
		{turns + "cachecontrol_test.go", "ccUpstream ccUpstream.fetch ccUpstream.got ccRefusal ccPost TestCacheControlFallback TestCacheControlRefusedInStream"},
		{almabase + "providers/gatewaylimits.go", "applyGatewayLimits"},
		{turns + "think_test.go", "chunks thinkView TestThinkStream TestSplitThinkText"},
		{almabase + "providers/gatewaylimits_test.go", "parseJSON TestApplyGatewayLimitsAPIFormat TestApplyGatewayLimitsKeepsFirstDuplicateID TestGatewayModelAPIFormat TestGatewayModelAPIFormatByName TestCustomAPIFormat"},
		{almabase + "turnprep/compact_test.go", "TestEffectiveContextWindow"},
	}},

	{"internal/harness/acpcli/alma_subagent_gen.go", "acpcli", `"bytes";"encoding/json";"os";"path/filepath";"regexp";"strconv";"strings";"time"`, []sourceFile{
		{sessions + "subagent.go", "SubagentBlock subagentSessionRE subagentConfigDirs readDirNames FindSubagentTranscript SubagentBlocks SubagentTranscriptReader NewSubagentTranscriptReader SubagentTranscriptReader.Read"},
	}},
	{"internal/harness/acpcli/alma_subagent_gen_test.go", "acpcli", `"encoding/json";"os";"path/filepath";"reflect";"testing"`, []sourceFile{
		{sessions + "subagent_test.go", "TestSubagentTranscripts TestSubagentReaderLookupThrottle"},
	}},
	{"internal/harness/acpcli/alma_guard_gen.go", "acpcli", `"context";"fmt";"math";"regexp";"strconv";"strings";"sync";"time"
 "github.com/nexmoe/BeePlayer/internal/ai"
 "github.com/nexmoe/BeePlayer/internal/ai/jsjson"`, []sourceFile{
		{sessions + "settlement.go", "NoToolResultRecorded maxSideChannelResults SideChannelResult sideEntry SideChannel NewSideChannel dupSuffixRE SideChannel.Seq SideChannel.Record SideChannel.Delete SideChannel.Get SideChannel.GetSince SideChannel.Clear IsUnfinishedToolState hasOutput Settled SettleUnfinishedToolPart"},
		{sessions + "contextwindow.go", "LongContextWindow ImplausibleWindow claudeCodeSpawnRE IsClaudeCodeAcp ReportedWindowFromSessionUpdate"},
		{sessions + "updates.go", "str dig"},
		{sessions + "toolerror.go", "rec"},
		{sessions + "compaction.go", "jsTrim isJSSpace"},
		{sessions + "manager.go", "AvailableCommand"},
		{sessions + "g_compactguard.go", "CompactAt UsedOf compactWindowRe CompactWindowOf CompactDue CompactCommand"},
		{sessions + "turnguard.go", "DefaultCancelGrace TurnHooks inflightPrompt ReplyEndGrace IsReplyUsageUpdate TurnGuard NewTurnGuard safe promptResult promptUntilReply TurnGuard.NoteReply TurnGuard.SetHooks TurnGuard.HasInflight TurnGuard.cancelledInflight TurnGuard.waitCancelled TurnGuard.LiveContextUsed TurnGuard.TurnContextUsed TurnGuard.Cancel TurnGuard.SoftCancel TurnGuard.Prompt"},
	}},
	{"internal/harness/acpcli/alma_guard_gen_test.go", "acpcli", `"context";"errors";"sync/atomic";"testing"
 "github.com/nexmoe/BeePlayer/internal/ai/jsjson"`, []sourceFile{
		{sessions + "fullstream_test.go", "TestSideChannelAndSettle TestSideChannelSequenceAndDelete"},
		{sessions + "turnguard_test.go", "TestGuardSettlesOnError TestGuardNothingInFlight"},
	}},
	{"internal/harness/alma_execution_gen.go", "harness", `"bytes";"errors";"encoding/json";"fmt";"iter";"log";"math";"regexp";"strings";"unicode"
 "github.com/nexmoe/BeePlayer/internal/ai"
 "github.com/nexmoe/BeePlayer/internal/ai/provider"
 "github.com/nexmoe/BeePlayer/internal/ai/jsjson"`, []sourceFile{
		{turns + "compact_gate.go", "outputTokenMax localGateMargin compactGate gateVerdict compactGate.decide compactGate.trigger compactGate.decideFull computeTotalContextTokens"},
		{turns + "compaction.go", "minStepsBetweenCompactions"},
		{turns + "compact_decide.go", "thrashReArmGrowthTokens thrashReArmThresholdTokens"},
		{turns + "tokenlimit_local.go", "opaqueRejectionMinTokens opaqueTooLargeRE opaqueBadRequestRE isOpaqueRejection isTokenLimitErr"},
		{"server-go/internal/turnprep/limits.go", "LimitKey"},
		{turns + "multimodal.go", "dedupeToolCallStream dedupeToolCallIds toolCallSignature isImageToolResultFile splitToolResultImages imagesUserMessage promoteToolResultImages"},
		{turns + "helpers.go", "isHollowAssistant dropHollowAssistantModelMessages"},
		{turns + "history.go", "invalidBase64Char attachmentUnavailable sanitizeModelMessages toolCallInputObject validToolName invalidToolRune providerToolName"},
		{turns + "reasoningloop.go", "loopWindow loopNeedle loopMinSpan loopMinRepeats loopCheckEvery ReasoningLoopMessage reasoningLooping"},
		{turns + "runaway.go", "runawayWindow runawayMaxPeriod runawayCheckEvery repeatingUnit readableUnit quoteUnit runawayNudge"},
		{turns + "runner.go", "maxAnnouncedContinues maxCutOffContinues announcedNudge announcedNextStep announcedCN announcedEN announcedSignOff announcedConditional announcedLastClause shouldAutoContinue"},
	}},
	{"internal/harness/alma_execution_gen_test.go", "harness", `"encoding/json";"fmt";"strings";"testing";"slices";"math"
 "github.com/nexmoe/BeePlayer/internal/ai/jsjson"
 "github.com/nexmoe/BeePlayer/internal/ai"
 "github.com/nexmoe/BeePlayer/internal/ai/provider"`, []sourceFile{
		{turns + "compact_gate.go", "newCompactGate"},
		{turns + "compact_gate_test.go", "gateFor usageOf TestCompactGateDecide"},
		{turns + "history_test.go", "TestProviderToolName"},
		{turns + "g337_toolinput_test.go", "TestG337ToolCallInputObject"},
		{turns + "tokenlimit_local_test.go", "TestTokenLimitErrDetection TestG281OpaqueRejection"},
		{turns + "anthropic_test.go", "TestDedupeToolCallStream TestDedupeToolCallIds TestPromoteToolResultImages"},
		{turns + "helpers_test.go", "TestDropHollowAssistant TestShouldAutoContinue TestAnnouncedNextStep"},
		{turns + "reasoningloop_test.go", "TestReasoningLooping"},
		{turns + "runaway_test.go", "TestRepeatingUnit TestReadableUnit"},
	}},
}

func main() {
	alma := flag.String("alma", "../alma", "local Alma Git checkout")
	rev := flag.String("rev", pinnedAlma, "Alma commit to import")
	check := flag.Bool("check", false, "check that the checked-in source matches the import")
	flag.Parse()
	if err := run(*alma, *rev, *check); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(alma, rev string, check bool) error {
	git := func(args ...string) ([]byte, error) {
		output, err := exec.Command("git", append([]string{"-C", alma}, args...)...).CombinedOutput()
		if err != nil {
			return nil, fmt.Errorf("Alma Git %v: %w\n%s", args, err, output)
		}
		return output, nil
	}
	resolved, err := git("rev-parse", "--verify", "--end-of-options", rev+"^{commit}")
	if err != nil {
		return err
	}
	commit := strings.TrimSpace(string(resolved))
	retry := module{retryOutput, "harness", `"errors";"math";"net/http";"regexp";"sort";"strconv";"strings";"time"`, retrySources}
	for _, mod := range append([]module{retry}, executionModules...) {
		if err := syncModule(mod, commit, git, check); err != nil {
			return err
		}
	}
	// Keep context-window usage and the cumulative usage used for billing distinct.
	usage, err := git("show", commit+":server-go/ai/usage.go")
	if err != nil {
		return err
	}
	usage = bytes.ReplaceAll(usage, []byte("github.com/yetone/alma/server-go/ai/"), []byte("github.com/nexmoe/BeePlayer/internal/ai/"))
	usage = append([]byte("// Ported from github.com/yetone/alma/server-go/ai (MIT License).\n\n"), usage...)
	if err := syncFile("internal/ai/usage.go", commit, usage, check); err != nil {
		return err
	}
	// Chat, its clipboard path, and exports must agree on math, tables, and links.
	const mdRoot = "desktop-native/third_party/mygo/"
	files, err := git("ls-tree", "-r", "--name-only", commit, "--", mdRoot+"ui/markdown/parser/")
	if err != nil {
		return err
	}
	for _, src := range append(strings.Fields(string(files)), mdRoot+"LICENSE") {
		raw, err := git("show", commit+":"+src)
		if err != nil {
			return err
		}
		if err := syncFile("internal/agent/markdownparser/"+filepath.Base(src), commit, raw, check); err != nil {
			return err
		}
	}
	for _, file := range []string{"searchlist.go", "searchlist_test.go", "testdata/cases.json"} {
		raw, err := git("show", commit+":"+almabase+"searchlist/"+file)
		if err != nil {
			return err
		}
		if strings.HasSuffix(file, ".go") {
			raw = append([]byte("// Ported from Alma server-go/internal/searchlist. MIT, see THIRD_PARTY_LICENSES.md.\n"), raw...)
		}
		if err := syncFile("internal/ui/sidebar/agentpane/internal/searchlist/"+file, commit, raw, check); err != nil {
			return err
		}
	}
	// Copy independent BYOK modules and protocol tests together. Keep
	// source imports private to the native adapter, with no Node dependency.
	for _, path := range []string{
		"turns/thinkingoff.go", "turns/thinkingoff_test.go", "turns/g407_dsmlorphan.go", "turns/dsml.go", "turns/dsml_test.go", "turns/dsml_broken_test.go", "turns/think.go",
		"providers/apikeys.go", "providers/apikeys_test.go", "providers/g399_multikey.go",
		"turns/sessionheaders.go", "turns/sessionheaders_test.go", "turns/requestshape.go",
		"turns/fetch.go", "turns/responses_sse_fix_test.go",
		"turns/watchdog.go", "turns/watchdog_userwait_test.go", "turns/watchdog_keepalive_test.go", "turns/watchdog_localmodel_test.go",
		"userwait/userwait.go", "userwait/userwait_test.go",
		"jsonx/jsonx_test.go", "jsonx/marshaljson_test.go", "jsonx/nil_object_test.go", "jsonx/object_test.go", "jsonx/parse_test.go", "jsonx/raw_test.go", "jsonx/ref_parse_test.go", "jsonx/str_swar_test.go", "jsonx/utf8_test.go",
		"turns/cachecontrol.go", "turns/refusedparams.go", "turns/refusedparams_test.go",
		"hermes/rjson.go", "hermes/rjson_test.go", "hermes/testdata/rjson-corpus.json", "lazyre/lazyre.go", "lazyre/lazyre_test.go", "jsonx/jsonx.go", "jsonx/parse.go", "jsonx/raw.go", "jsonx/utf8.go",
	} {
		file := almabase + path
		raw, err := git("show", commit+":"+file)
		if err != nil {
			return err
		}
		output := byokPath + "internal/" + path
		if strings.HasSuffix(path, ".json") {
			if err := syncFile(output, commit, raw, check); err != nil {
				return err
			}
			continue
		}
		if rest, ok := strings.CutPrefix(path, "turns/"); ok {
			output = byokPath + rest
		} else if rest, ok := strings.CutPrefix(path, "providers/"); ok {
			output = byokPath + rest
		}
		header := fmt.Sprintf("// Code generated by scripts/sync_alma_agent.go. DO NOT EDIT.\n// Alma commit %s. Source: %s\n// Copyright (c) 2025-2026 yetone. MIT, see THIRD_PARTY_LICENSES.md.\n\n", commit, file)
		// BeePlayer has no nodebridge. Only the watchdog's timeout fields
		// cross that boundary. The local model test invokes localModel directly.
		src := strings.NewReplacer("package turns\n", "package byok\n", "package providers\n", "package byok\n",
			`"github.com/yetone/alma/server-go/internal/nodebridge"`, "",
			"nodebridge.TurnPrepareResponse", "timeouts", "nodebridge.TurnError", "timeoutError",
			`"github.com/yetone/alma/server-go/internal/providers"`, "",
			`providers.NodeTypeError(msg, "")`, `fmt.Errorf("invalid custom header: %s", msg)`,
			"_ = providers.WithLocalModelNotice(ctx, wd.localModel)", "_ = ctx",
			"github.com/yetone/alma/server-go/ai", "github.com/nexmoe/BeePlayer/internal/ai",
			"github.com/yetone/alma/server-go/internal/", "github.com/nexmoe/BeePlayer/internal/harness/byok/internal/",
		).Replace(string(raw))
		formatted, err := format.Source([]byte(header + src))
		if err != nil {
			return err
		}
		if err = syncFile(output, commit, formatted, check); err != nil {
			return err
		}
	}
	// These ACP SDK files have no BeePlayer-specific behavior. Import
	// them intact, including the peer used by the upstream regression tests.
	for _, file := range []string{"client.go", "sysprompt.go", "fakeagent_test.go", "sysprompt_test.go"} {
		raw, err := git("show", commit+":server-go/ai/acp/"+file)
		if err != nil {
			return err
		}
		const header = "// Ported from github.com/yetone/alma/server-go/ai (MIT License).\n\n"
		src := header + strings.ReplaceAll(string(raw), `"github.com/yetone/alma/server-go/ai/`, `"github.com/nexmoe/BeePlayer/internal/ai/`)
		if err := syncFile("internal/ai/acp/"+file, commit, []byte(src), check); err != nil {
			return err
		}
	}
	return nil
}

func syncModule(mod module, commit string, git func(...string) ([]byte, error), check bool) error {
	var source bytes.Buffer
	fmt.Fprintln(&source, "// Code generated by scripts/sync_alma_agent.go. DO NOT EDIT.")
	fmt.Fprintf(&source, "// Alma commit %s.\n", commit)
	for _, file := range mod.files {
		fmt.Fprintln(&source, "// Source:", file.path)
	}
	fmt.Fprintln(&source, "// Copyright (c) 2025-2026 yetone. MIT, see THIRD_PARTY_LICENSES.md.")
	fmt.Fprintf(&source, "\npackage %s\n\nimport (\n%s\n)\n", mod.pkg, strings.Replace(strings.ReplaceAll(mod.imports, ";", "\n"), "\n ", "\n\n", 1))
	rewrite := strings.NewReplacer(
		"floorF(", "math.Floor(",
		"redactSecrets(", "SanitizeDiagnostic(",
		"so Alma stopped it", "so BeePlayer stopped it",
		"output reached Alma", "output reached BeePlayer",
		"nodebridge.TurnError", "almaRetryError",
		"nodebridge.TurnRetryState", "almaRetryState",
		"lazyre.New", "regexp.MustCompile",
		"jsonx.TrimJS", "almaTrimJS",
		"jsonx.StringToNumber", "almaStringToNumber",
		"TrimJS", "almaTrimJS",
		"StringToNumber", "almaStringToNumber",
	)
	for _, file := range mod.files {
		content, err := git("show", commit+":"+file.path)
		if err != nil {
			return err
		}
		declarations, err := selectDeclarations(file, content)
		if err != nil {
			return err
		}
		// The sidebar has no Node bridge. Keep the upstream gate's JSON
		// constructor with its wire-format tests and use BeePlayer's jsjson.
		switch file.path {
		case almabase + "herdrtranscript/helpers.go", almabase + "herdrtranscript/parse_agy.go":
			// The SDK has a different ordered JSON object. Skip unsafe keys and
			// invalid argument arrays instead of requesting Alma's Node fallback.
			declarations = strings.NewReplacer(
				"jsonx.ToString(", "fmt.Sprint(", "jsonx.", "jsjson.",
				"r.Val(k)", "getU(r,k)", "get(q,", "getU(q,", "!isObj(q) || ", "",
				"obj(", "jsjson.Obj(", "undefined", "undefined", "undef", "jsjson.Undefined",
				"unsure() // Object.entries of an array", "return name, a",
				"unsure()", "continue",
			).Replace(declarations)
		case sessions + "agysubagents.go":
			declarations = strings.Replace(declarations, "locate(t *agyTask, roots []string) {", "locate(t *agyTask, roots []string) {\n if !subagentSessionRE.MatchString(a.session) { return }", 1)
			declarations = strings.NewReplacer("herdrtranscript.AgyDataDirs(\"\", nil)", "agyDataDirs(\"\")", "herdrtranscript.FindAgyTranscript", "findAgyTranscript").Replace(declarations)
		case sessions + "agysubagents_test.go":
			declarations = strings.ReplaceAll(declarations, "g.r.s.agy", "g.agy")
		case almabase + "gallery/joined.go":
			// The composer has already applied EXIF orientation before slicing.
			declarations = strings.NewReplacer("upright.Decode(data)", "image.Decode(bytes.NewReader(data))", "0o755", "0o700").Replace(declarations)
		case nativeApp + "messages_tool_task.go":
			// All BeePlayer tool names are fields, including dynamic ACP tools.
			declarations = strings.NewReplacer(
				"api.Part", "harness.Part",
				"!pt.IsTool()", "pt.Type!=harness.PartToolCall && pt.Type!=harness.PartToolResult",
				"msgToolName(pt)", "pt.ToolName",
				`if pt.Type == "dynamic-tool" {
				pt.ToolName = n
			} else {
				pt.Type = "tool-" + n
			}`, "pt.ToolName=n",
			).Replace(declarations)
		case nativeApp + "w5_reasoning.go":
			declarations = strings.NewReplacer("api.Part", "harness.Part", "strings.HasPrefix(pt.MediaType,", "strings.HasPrefix(strings.ToLower(pt.MediaType),").Replace(declarations)
		case nativeApp + "n1_messages.go", nativeApp + "n1_promote_test.go":
			// Preserve the native message envelope and use BeePlayer's typed parts.
			declarations = strings.NewReplacer(
				"api.Message", "answerMessage", "api.Part", "Part",
				`msgMetaBool(m, "stopped")`, "m.Metadata.Stopped",
				"var endReason string", "endReason:=m.Metadata.TurnEndReason",
				`msgMeta(m, "turnEndReason", &endReason) && `, "",
				"p.IsTool()", "p.Type==PartToolCall || p.Type==PartToolResult",
				`for _, key := range []string{"providerMetadata", "providerOptions"}`, `for _, raw := range []json.RawMessage{pt.ProviderMetadata, pt.ProviderOptions}`,
				"msgRawField(pt, key, &meta)", "json.Unmarshal(raw,&meta)==nil",
			).Replace(declarations)
		case turns + "compact_gate.go":
			declarations = strings.NewReplacer(
				"jsonx.Parse(settings)", "jsjson.Decode(settings)",
				"jsonx.AsObject(v)", "v.(*jsjson.Object)",
				`switch t := o.Val("threshold").(type) {`, "value,_ := o.Get(\"threshold\")\n switch t := value.(type) {",
				"jsonx.Truthy(t)", `t != false && t != ""`,
			).Replace(declarations)
		case turns + "helpers.go":
			declarations = strings.ReplaceAll(declarations, "jsTrim(", "TrimJS(")
		case turns + "tokenlimit_local_test.go":
			declarations = strings.ReplaceAll(declarations, "&nodebridge.SummaryError{IsError: true, Message:", "&provider.APICallError{Message:")
		}
		if mod.pkg == "byok" {
			source.WriteString(strings.ReplaceAll(declarations, "jsTrim(", "jsonx.TrimJS("))
		} else {
			source.WriteString(rewrite.Replace(declarations))
		}
	}
	generated, err := format.Source(source.Bytes())
	if err != nil {
		return fmt.Errorf("format imported %s: %w", mod.output, err)
	}
	return syncFile(mod.output, commit, generated, check)
}

func syncFile(output, commit string, generated []byte, check bool) error {
	if check {
		onDisk, err := os.ReadFile(output)
		if err != nil {
			return err
		}
		if !bytes.Equal(onDisk, generated) {
			return fmt.Errorf("%s differs from Alma %s; review and regenerate it", output, commit)
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(output), 0755); err != nil {
		return err
	}
	return os.WriteFile(output, generated, 0o644)
}

func selectDeclarations(source sourceFile, raw []byte) (string, error) {
	files := token.NewFileSet()
	file, err := parser.ParseFile(files, source.path, raw, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return "", err
	}
	pending := make(map[string]bool)
	for _, name := range strings.Fields(source.names) {
		pending[name] = true
	}
	var output strings.Builder
	for _, declaration := range file.Decls {
		names, start := declarationNames(declaration)
		matches := 0
		for _, name := range names {
			if pending[name] {
				matches++
				delete(pending, name)
			}
		}
		if matches == 0 {
			continue
		}
		if matches != len(names) {
			return "", fmt.Errorf("%s: review changed declaration group %v", source.path, names)
		}
		output.Write(raw[files.Position(start).Offset:files.Position(declaration.End()).Offset])
		output.WriteString("\n\n")
	}
	if len(pending) != 0 {
		return "", fmt.Errorf("%s: missing declarations %v", source.path, pending)
	}
	return output.String(), nil
}

func declarationNames(node ast.Decl) ([]string, token.Pos) {
	switch declaration := node.(type) {
	case *ast.FuncDecl:
		if declaration.Recv != nil {
			typ := declaration.Recv.List[0].Type
			if star, ok := typ.(*ast.StarExpr); ok {
				typ = star.X
			}
			if id, ok := typ.(*ast.Ident); ok {
				start := declaration.Pos()
				if declaration.Doc != nil {
					start = declaration.Doc.Pos()
				}
				return []string{id.Name + "." + declaration.Name.Name}, start
			}
		} else {
			start := declaration.Pos()
			if declaration.Doc != nil {
				start = declaration.Doc.Pos()
			}
			return []string{declaration.Name.Name}, start
		}
	case *ast.GenDecl:
		if declaration.Tok == token.TYPE && len(declaration.Specs) == 1 {
			start := declaration.Pos()
			if declaration.Doc != nil {
				start = declaration.Doc.Pos()
			}
			return []string{declaration.Specs[0].(*ast.TypeSpec).Name.Name}, start
		}
		if declaration.Tok == token.CONST || declaration.Tok == token.VAR {
			var names []string
			for _, spec := range declaration.Specs {
				for _, name := range spec.(*ast.ValueSpec).Names {
					names = append(names, name.Name)
				}
			}
			start := declaration.Pos()
			if declaration.Doc != nil {
				start = declaration.Doc.Pos()
			}
			return names, start
		}
	}
	return nil, node.Pos()
}
