import java.nio.file.*;
import java.util.*;
import java.nio.charset.StandardCharsets;
import org.apache.ibatis.session.Configuration;
import org.apache.ibatis.builder.xml.XMLMapperBuilder;
import org.apache.ibatis.reflection.ParamNameResolver;

public class Compare {
    public static class Customer {
        public int getId() { return 17; }
    }

    public interface Mapper {
        void multi(Customer customer, String status);
    }

    // 直接取 MyBatis 产生的 SQL、实际绑定值与 JDBC 元数据，作为 Go 端的独立期望值。
    public static void main(String[] args) throws Exception {
        var cfg = new Configuration();
        cfg.setUseActualParamName(false);
        try(var in = Files.newInputStream(Path.of(args[0]))) {
            new XMLMapperBuilder(in, cfg, args[0], cfg.getSqlFragments()).parse();
        }
        for (boolean active : List.of(true,false)) {
            var params = new HashMap<String,Object>();
            params.put("status", active ? "O'Reilly" : null);
            params.put("ids", active ? List.of(31,45) : List.of());
            compare(cfg, "query", params);
        }
        var customer = new Customer();
        compare(cfg, "bean", customer);
        // 让 MyBatis 根据真实方法签名生成 paramN 和数字回退名。
        var method = Mapper.class.getMethod("multi", Customer.class, String.class);
        var resolver = new ParamNameResolver(cfg, method);
        compare(cfg, "multi", resolver.getNamedParams(new Object[]{customer, "open"}));
        compare(cfg, "nested", Map.of("user.id", 99, "user", Map.of("id", 7)));
        compare(cfg, "union", Map.of("ids", List.of(11, 22)));
        compare(cfg, "trim", Map.of("status", "done", "id", 7));
    }

    static void compare(Configuration cfg, String id, Object params) {
        var bound = cfg.getMappedStatement("orders." + id).getBoundSql(params);
        var encoder = Base64.getEncoder();
        System.out.println(encoder.encodeToString(bound.getSql().getBytes(StandardCharsets.UTF_8)));
        var values = new ArrayList<String>();
        for (var mapping : bound.getParameterMappings()) {
            var key = mapping.getProperty();
            var value = bound.hasAdditionalParameter(key)
                ? bound.getAdditionalParameter(key) : cfg.newMetaObject(params).getValue(key);
            values.add(String.valueOf(value) + "|" + Objects.toString(mapping.getJdbcType(), "") + "|" + mapping.getMode());
        }
        System.out.println(String.join(";", values));
    }
}
