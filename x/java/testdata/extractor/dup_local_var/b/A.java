package dupvar;

import java.io.ByteArrayInputStream;
import java.io.IOException;
import java.io.InputStream;
import java.util.List;

public class Runner {
    public void run(List<String> xs) throws IOException {
        for (String pd : xs) {
            System.out.println(pd);
        }
        try (InputStream in = new ByteArrayInputStream(new byte[0])) {
            System.out.println(in);
        } catch (IOException e) {
            System.out.println(e);
        }
        if (xs != null) {
            String local = xs.toString();
            System.out.println(local);
        }
        for (String x : xs) {
            switch (x) {
                case "a" -> {
                    String sw = x;
                    System.out.println(sw);
                }
                default -> {
                    String sw = x;
                    System.out.println(sw);
                }
            }
        }
    }
}
