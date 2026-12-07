import SwiftUI

struct DeleteNote: View {
    let configState: ConfigState
    let id: String

    var body: some View {
        let aliasesNamingIt = configState.aliases(of: id)
        let aliasItems = aliasesNamingIt.map { named in
            named.namesNoOtherProvider
                ? (L("Alias"), "\(named.alias) → \(named.models.joined(separator: ", "))")
                : (L("From alias"), "\(named.alias): \(named.models.joined(separator: ", "))")
        }
        let priceItems = configState.prices(of: id).map { (L("Price"), $0) }
        let deletedItems = aliasItems + priceItems
        Text(L("Clients calling \(id)/<model> will get an error."))
        if !deletedItems.isEmpty {
            VStack(alignment: .leading, spacing: 6) {
                Text(L("Deleted with it")).font(.ui(0.846, .medium)).foregroundStyle(Ink.bad)
                Grid(alignment: .leading, horizontalSpacing: 10, verticalSpacing: 4) {
                    ForEach(deletedItems, id: \.1) { kind, name in
                        GridRow {
                            Text(kind).foregroundStyle(Ink.muted)
                            Text(name).font(.code()).foregroundStyle(Ink.fg).lineLimit(1).truncationMode(.middle)
                        }
                    }
                }
            }
            .padding(.horizontal, 12).padding(.vertical, 10)
            .frame(maxWidth: .infinity, alignment: .leading)
            .bg(Ink.badSoft, in: .rect(cornerRadius: 9))
        }
        if aliasesNamingIt.contains(where: \.namesNoOtherProvider) {
            Text(L("To keep an alias, point it at another model in Aliases first."))
        }
    }
}
