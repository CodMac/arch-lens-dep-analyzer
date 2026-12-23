package recv;

import java.util.List;
import java.util.function.Supplier;

public class InferUser {
  public void run(List<Item> list) {
    list.forEach(x -> {
      x.getName();
      x.getChild().getName();
      String n = x.name;
    });
    list.forEach(x -> {
      Supplier<String> s = x::getName;
    });
  }
}
