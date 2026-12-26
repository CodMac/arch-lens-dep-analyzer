package p2;

import p1.AResource;

public class ShadowUser {
  public void run() {
    java.util.function.Function<AResource, String> f = AResource::getAnotherString;
  }
}
