package inferred;

import java.util.List;

public class InferUser {

  public String run(List<Item> list) {
    return list.stream()
        .map(x -> x.getName())
        .findFirst()
        .orElse(null);
  }

  public static class Item {
    public String getName() {
      return "item";
    }
  }
}
