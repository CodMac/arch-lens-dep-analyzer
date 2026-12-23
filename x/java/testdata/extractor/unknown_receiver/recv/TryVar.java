package recv;

import java.io.StringReader;

public class TryVar {
  public void run() throws Exception {
    try (var r = new StringReader("x")) {
      r.read();
    }
  }
}
