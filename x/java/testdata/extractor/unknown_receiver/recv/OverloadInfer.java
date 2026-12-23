package recv;

import java.util.List;

public class OverloadInfer {
  public Integer getName() {
    return Integer.valueOf(1);
  }

  public void take(String s) {
  }

  public void take(Integer i) {
  }

  public void run(List<Item> list) {
    list.forEach(x -> take(x.getName()));
  }
}
