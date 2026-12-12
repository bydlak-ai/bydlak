<?php
// Lists inventory items.
require __DIR__ . '/vendor/autoload.php';

function list_items(PDO $db): array {
    $stmt = $db->query('SELECT id, name FROM items');
    return $stmt->fetchAll();
}

$db = new PDO(getenv('DATABASE_URL'));
foreach (list_items($db) as $item) {
    echo $item['name'], "\n";
}
