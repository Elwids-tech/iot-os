<?php

declare(strict_types=1);

namespace App\Support\Contract;

use Illuminate\Routing\Route;
use Illuminate\Routing\Router;
use stdClass;

/**
 * contracts/openapi/unlisted-routes.json: every route the application serves that the
 * public contract does not describe (`api/internal/*`, the health routes, the OAuth
 * and MCP routes and the rest outside `api/v1` and `api/integration/v1`).
 *
 * With openapi.json it is the whole list of what the application answers, which is
 * what another build of the API is measured against (spec 041,
 * specs/041-laravel-go-api/contracts/conformance.md). It is generated and
 * drift-checked like the document, so the list never depends on anyone remembering a
 * route.
 */
final class UnlistedRoutes
{
    public const VERSION = 1;

    /**
     * Routes a development tool adds on a developer's machine only (Laravel Boost's
     * browser log receiver, when the application is local and in debug). They are not
     * part of what the application serves, and the file must be the same everywhere.
     */
    private const DEVELOPMENT_PREFIXES = ['_boost/'];

    /**
     * @return array{version: int, routes: list<array{id: string, name: string|null, methods: list<string>, path: string, where: array<string, string>|stdClass, middleware: list<string>}>}
     */
    public static function export(): array
    {
        $routes = [];
        foreach (app(Router::class)->getRoutes()->getRoutes() as $route) {
            if (ContractRoutes::inScope($route) || self::development($route)) {
                continue;
            }
            $methods = ContractRoutes::methods($route);
            sort($methods);
            $path = '/'.ltrim($route->uri(), '/');
            $routes[] = [
                'id' => self::id($route, $methods, $path),
                'name' => $route->getName(),
                'methods' => $methods,
                'path' => $path,
                // A parameter's pattern, as `storage/{path}` takes the rest of the path with `.*`.
                'where' => $route->wheres === [] ? new stdClass : collect($route->wheres)->sortKeys()->all(),
                // What the route declares. A controller's own middleware is left out: it can
                // depend on configuration (the payment provider's signature check is added
                // only when a secret is set), and this file must be the same everywhere.
                'middleware' => array_values(array_diff(
                    array_filter((array) $route->middleware(), is_string(...)),
                    (array) $route->excludedMiddleware(),
                )),
            ];
        }
        usort($routes, static fn (array $a, array $b): int => [$a['path'], $a['methods']] <=> [$b['path'], $b['methods']]);

        $ids = array_column($routes, 'id');
        if (count($ids) !== count(array_unique($ids))) {
            $repeated = array_keys(array_filter(array_count_values($ids), static fn (int $count): bool => $count > 1));
            throw new ContractException('Two routes outside the contract share the name '.implode(', ', $repeated).'; a route name must be unique.');
        }

        return ['version' => self::VERSION, 'routes' => $routes];
    }

    public static function development(Route $route): bool
    {
        return array_any(self::DEVELOPMENT_PREFIXES, static fn (string $prefix): bool => str_starts_with(ltrim($route->uri(), '/'), $prefix));
    }

    public static function encode(): string
    {
        return ContractJson::encode(self::export());
    }

    /**
     * The route's name, or `METHOD /path` for a route without one. The other build's
     * gate list names an unlisted route by this.
     *
     * @param  list<string>  $methods
     */
    private static function id(Route $route, array $methods, string $path): string
    {
        return $route->getName() ?? implode('|', $methods).' '.$path;
    }
}
