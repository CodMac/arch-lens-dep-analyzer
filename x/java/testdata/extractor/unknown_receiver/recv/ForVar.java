package recv;

import java.util.List;

public class ForVar {
  public void run(List<Item> items) {
    for (var it : items) {
      it.getName();
    }
  }
}
