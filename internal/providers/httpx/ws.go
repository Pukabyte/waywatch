package httpx

// Anchor the WebSocket dependency used by adapters' EventStreamer
// implementations (github.com/coder/websocket, ISC license). Adapters must
// dial with websocket.DialOptions{HTTPClient: cfg.HTTP} so the network
// policy applies to event streams too.
import _ "github.com/coder/websocket"
