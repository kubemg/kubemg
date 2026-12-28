package bastion

import (
	"testing"
)

// The agent sends the verdict and closes straight behind it, so both can be
// waiting by the time the output is read. A failed command must still be one.
func TestAVerdictBufferedBehindTheCloseIsRead(t *testing.T) {
	verdict := append([]byte{channelError}, `{"status":"Failure","message":"command terminated with exit code 1"}`...)
	for range 200 { // the order used to be a coin toss
		stream := newStream("s1", deliveringTunnel())
		stream.deliver(StreamData{Data: append([]byte{channelStdout}, "partial"...)})
		stream.deliver(StreamData{Data: verdict})
		stream.Close(nil)

		result, err := pumpExec(t.Context(), stream, nil)
		if err != nil {
			t.Fatal(err)
		}
		if !result.Failed || string(result.Stdout) != "partial" {
			t.Fatalf("read as failed=%v with output %q", result.Failed, result.Stdout)
		}
	}
}
