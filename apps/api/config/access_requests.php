<?php

declare(strict_types=1);

// Requests for access from the platform's public site, sent by email until self sign-up
// opens (spec 035). Off while `to` is empty: the form's address then answers 404.
return [
    // The address each request is emailed to.
    'to' => trim((string) env('ACCESS_REQUEST_EMAIL', '')),
    // Where a browser goes after posting the form; `?sent=1` or `?error=1` is added.
    'return_url' => trim((string) env('ACCESS_REQUEST_RETURN_URL', '')),
];
