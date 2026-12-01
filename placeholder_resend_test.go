package whatsmeow

import (
	"testing"

	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/types"
)

func lidJID(user string, device uint8) types.JID {
	jid := types.NewADJID(user, 0, device)
	jid.Server = types.HiddenUserServer
	return jid
}

// A lead from an ad writes from a LID; the phone may keep the chat under the
// phone number, so the request also carries the phone-number key.
func TestAlternateAddressingDirectFromLID(t *testing.T) {
	pn := types.NewADJID("558185258741", 0, 0)
	info := &types.MessageInfo{MessageSource: types.MessageSource{
		Chat:      lidJID("62986316189865", 0).ToNonAD(),
		Sender:    lidJID("62986316189865", 0),
		SenderAlt: pn,
	}}

	chat, sender := alternateAddressing(info)

	if chat.String() != "558185258741@s.whatsapp.net" || sender != pn {
		t.Fatalf("got chat %s sender %s", chat, sender)
	}
}

func TestAlternateAddressingWithoutAlt(t *testing.T) {
	info := &types.MessageInfo{MessageSource: types.MessageSource{
		Chat:   lidJID("62986316189865", 0).ToNonAD(),
		Sender: lidJID("62986316189865", 0),
	}}

	if chat, _ := alternateAddressing(info); !chat.IsEmpty() {
		t.Fatalf("expected no alternate, got %s", chat)
	}
}

func TestAlternateAddressingGroupKeepsChat(t *testing.T) {
	group := types.NewJID("120363000000000000", types.GroupServer)
	pn := types.NewADJID("558185258741", 0, 0)
	info := &types.MessageInfo{MessageSource: types.MessageSource{
		Chat:      group,
		Sender:    lidJID("62986316189865", 0),
		SenderAlt: pn,
		IsGroup:   true,
	}}

	chat, sender := alternateAddressing(info)

	if chat != group || sender != pn {
		t.Fatalf("got chat %s sender %s", chat, sender)
	}
}

func TestAlternateAddressingFromMeUsesRecipientAlt(t *testing.T) {
	own := types.NewADJID("554384483502", 0, 0)
	info := &types.MessageInfo{MessageSource: types.MessageSource{
		Chat:         lidJID("62986316189865", 0).ToNonAD(),
		Sender:       own,
		IsFromMe:     true,
		RecipientAlt: types.NewADJID("558185258741", 0, 0),
	}}

	chat, sender := alternateAddressing(info)

	if chat.String() != "558185258741@s.whatsapp.net" || sender != own {
		t.Fatalf("got chat %s sender %s", chat, sender)
	}
}

func TestBuildPlaceholderResendRequestKeepsKeyOrder(t *testing.T) {
	first := &waCommon.MessageKey{RemoteJID: new("62986316189865@lid")}
	second := &waCommon.MessageKey{RemoteJID: new("558185258741@s.whatsapp.net")}

	reqs := buildPlaceholderResendRequest(first, second).GetProtocolMessage().GetPeerDataOperationRequestMessage().GetPlaceholderMessageResendRequest()

	if len(reqs) != 2 || reqs[0].GetMessageKey() != first || reqs[1].GetMessageKey() != second {
		t.Fatalf("unexpected requests: %v", reqs)
	}
}
